package worker

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// maxTakes bounds the cache; past it, takes that are over are forgotten (the service still knows them).
const maxTakes = 1024

// textLimit is the service's limit for description and lyrics together, in characters.
const textLimit = workerapi.MaxText

// sampleRate is the service's, fixed: an audio event counts samples at it.
const sampleRate = 48000

// take is what the worker derived from a take's events so far. A cache: after a restart it reads from 0 again.
type take struct {
	mu     sync.Mutex
	seeded bool
	seed   int64
	cursor int64 // seq of the last event read
	status string
	final  bool // over: the events are read to the end, the service is not asked again
	stage  string
	frac   float64
	plan   *workerapi.Plan
	secs   float64
	errMsg string
}

func mapStatus(s string) string {
	switch s {
	case "created", "queued":
		return workerapi.StatusQueued
	case "complete":
		return workerapi.StatusDone
	case "stopped":
		return workerapi.StatusStopped
	case "failed":
		return workerapi.StatusFailed
	default: // running, pausing, paused; and a status the service adds later is a take still under way
		return workerapi.StatusRunning
	}
}

func final(status string) bool {
	return status == workerapi.StatusDone || status == workerapi.StatusStopped || status == workerapi.StatusFailed
}

func (s *Server) record(w http.ResponseWriter, r *http.Request) {
	var req workerapi.RecordRequest
	if !httpx.DecodeJSON(w, r, &req, workerapi.MaxRequestBytes) { // more than that the service would refuse
		return
	}
	if req.Count == 0 {
		req.Count = 1
	}
	switch {
	case strings.TrimSpace(req.Caption) == "":
		httpx.WriteError(w, http.StatusBadRequest, "caption is required")
		return
	case req.Count < 1 || req.Count > 8:
		httpx.WriteError(w, http.StatusBadRequest, "count must be 1 to 8")
		return
	case req.Seconds < 0 || req.BPM < 0 || req.Beats < 0 || req.Seed < 0:
		httpx.WriteError(w, http.StatusBadRequest, "seconds, bpm, beats and seed must not be negative")
		return
	case req.Octaves < -workerapi.MaxOctaves || req.Octaves > workerapi.MaxOctaves:
		httpx.WriteError(w, http.StatusBadRequest, "octaves must be -2 to 2")
		return
	}
	s.once(w, r, req.Key, func() (workerapi.RecordResponse, error) { return s.start(r.Context(), req) })
}

// once answers a request that starts takes: with what start returns, or, for a key seen before, with what the first
// request of that key got.
func (s *Server) once(w http.ResponseWriter, r *http.Request, key string, start func() (workerapi.RecordResponse, error)) {
	a, first := s.claim(key)
	if first {
		a.out, a.err = start()
		s.answer(key, a)
	} else {
		s.log.Debug(msgWaits)
		select {
		case <-a.done:
		case <-r.Context().Done():
			return
		}
	}
	var he *holdError
	switch {
	case a.err == nil:
		httpx.WriteJSON(w, http.StatusOK, a.out)
	case errors.Is(a.err, errLocked):
		httpx.WriteError(w, http.StatusServiceUnavailable, "the Mac is busy with another render")
	case errors.As(a.err, &he):
		httpx.ServerError(w, r, he.err, "render lock failed")
	default:
		s.fail(w, r, a.err)
	}
}

// maxAnswers bounds the answers kept for repeated requests. The app repeats a request within minutes; by the time
// this many others came after it, nobody asks for it any more.
const maxAnswers = 256

// createTimeout bounds the calls that start takes. They do not end with the request, so they need an end of their
// own; the service answers within a second, and the client gives each call 30 s.
const createTimeout = 2 * time.Minute

// msgWaits is logged by a record request that found its key taken, before it waits for that answer.
const msgWaits = "record request waits for the answer to its key"

// answer is what a record request with a key got. done closes once out and err are set.
type answer struct {
	done chan struct{}
	out  workerapi.RecordResponse
	err  error
}

// holdError is a render lock that could not be taken for another reason than being held.
type holdError struct{ err error }

func (e *holdError) Error() string { return "render lock: " + e.err.Error() }
func (e *holdError) Unwrap() error { return e.err }

// claim returns the answer of the request named key and whether the caller is the one to produce it. Whoever comes
// second, while the first is under way or after it, gets the first's answer and starts nothing. A request without
// a key is always the first.
func (s *Server) claim(key string) (a *answer, first bool) {
	if key == "" {
		return &answer{done: make(chan struct{})}, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.answers[key]; a != nil {
		return a, false
	}
	a = &answer{done: make(chan struct{})}
	s.answers[key] = a
	return a, true
}

// answer publishes a, which the caller has filled. A failure is told to the requests already waiting and then
// forgotten: nothing was started, the app's next try must reach the service again.
func (s *Server) answer(key string, a *answer) {
	defer close(a.done)
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.err != nil {
		delete(s.answers, key)
		return
	}
	// Only answered requests are counted and dropped: one still under way has requests waiting on it.
	s.answered = append(s.answered, key)
	for len(s.answered) > maxAnswers {
		delete(s.answers, s.answered[0])
		s.answered = s.answered[1:]
	}
}

// holdFor takes the render lock for a request that starts takes and returns the context its calls to the service
// run on. Not the request's cancellation: once the service has the request its takes render, whether the app still
// listens or not. Giving up half-way would free the lock under them and lose their ids. Only the worker's own end
// stops the calls. The caller settles the hold and calls done.
func (s *Server) holdFor(ctx context.Context) (_ context.Context, done func(), _ error) {
	if err := s.hold(); err != nil {
		if errors.Is(err, errLocked) {
			return nil, nil, err
		}
		return nil, nil, &holdError{err: err}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), createTimeout)
	stop := context.AfterFunc(s.ctx, cancel)
	return ctx, func() { stop(); cancel() }, nil
}

// start takes the render lock and has the service start the takes of req.
func (s *Server) start(ctx context.Context, req workerapi.RecordRequest) (workerapi.RecordResponse, error) {
	ctx, done, err := s.holdFor(ctx)
	if err != nil {
		return workerapi.RecordResponse{}, err
	}
	defer done()

	in := newSong{
		Caption: req.Caption, Lyrics: req.Lyrics, Duration: req.Seconds, BPM: req.BPM, Keyscale: req.Keyscale,
		Timesignature: req.Beats, Language: req.Language, Seed: req.Seed, Batch: req.Count,
	}
	if strings.TrimSpace(req.Score) != "" {
		in.Score, in.YuE2Plan = toFollow(req.Score, req.Octaves), "melody"
		in.BPM, in.Keyscale, in.Timesignature = 0, "", 0
		in.Duration = min(in.Duration, workerapi.MaxTuneSeconds)
	}
	made, err := s.music.create(ctx, in)
	if wantsWords(err) {
		made, err = s.music.create(ctx, inWords(in))
	}
	if err != nil {
		s.settle(nil)
		return workerapi.RecordResponse{}, err
	}
	ids := made.Batch
	if len(ids) == 0 {
		ids = []string{made.ID}
	}
	for _, id := range ids {
		if !takeID.MatchString(id) {
			s.settle(nil)
			return workerapi.RecordResponse{}, &upstreamError{status: http.StatusBadGateway, msg: "unreadable reply"}
		}
	}
	out := workerapi.RecordResponse{Takes: make([]workerapi.Take, 0, len(ids))}
	for i, id := range ids {
		// The reply's status is the first take's; the others wait behind it.
		status := workerapi.StatusQueued
		if id == made.ID {
			status = mapStatus(made.Status)
		}
		seed := made.Options.Seed + int64(i)
		t := s.take(id)
		t.mu.Lock()
		t.seeded, t.seed = true, seed
		t.mu.Unlock()
		out.Takes = append(out.Takes, workerapi.Take{ID: id, Status: status, Seed: seed})
	}
	s.settle(ids)
	s.log.Info("takes started", "count", len(ids), "first", ids[0])
	return out, nil
}

// wantsWords reports the refusal of a model that takes tempo, key and metre only as words of the description
// (YuE2, ACE-Step 1.0), where the others take them as values. The app need not know which model is loaded: the
// worker asks with values first and says it in words when told to.
func wantsWords(err error) bool {
	var up *upstreamError
	return errors.As(err, &up) && up.status == http.StatusBadRequest &&
		strings.Contains(up.msg, "include tempo, key and meter in the description")
}

// inWords moves tempo, key and metre from their fields to the end of the description.
func inWords(in newSong) newSong {
	var parts []string
	if in.BPM > 0 {
		parts = append(parts, strconv.Itoa(in.BPM)+" BPM")
	}
	if in.Keyscale != "" {
		parts = append(parts, "in "+in.Keyscale)
	}
	if in.Timesignature > 0 {
		parts = append(parts, strconv.Itoa(in.Timesignature)+"/4 time")
	}
	if len(parts) > 0 {
		suffix := ", " + strings.Join(parts, ", ") + "."
		caption := []rune(strings.TrimRight(strings.TrimSpace(in.Caption), ".,;"))
		// The app sized description and lyrics to the service's limit without these words: make room for them
		// at the description's end, on a word, never in the lyrics.
		room := textLimit - len([]rune(in.Lyrics)) - len([]rune(suffix))
		if room > 0 && len(caption) > room {
			cut := strings.TrimRight(string(caption[:room]), " ")
			if i := strings.LastIndexAny(cut, " ,"); i > 0 {
				cut = cut[:i]
			}
			caption = []rune(strings.TrimRight(cut, " .,;"))
		}
		in.Caption = string(caption) + suffix
	}
	in.BPM, in.Keyscale, in.Timesignature = 0, "", 0
	return in
}

func (s *Server) show(w http.ResponseWriter, r *http.Request, id string) {
	t, err := s.refresh(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request, id string) {
	// Asked first: the service answers a POST for an unknown song with 400, which must stay a 404 here.
	was, err := s.refresh(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if final(was.Status) { // nothing left to stop; the app gets the take as it ended
		httpx.WriteJSON(w, http.StatusOK, was)
		return
	}
	if err := s.music.stop(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.refresh(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

// take returns the cache entry of id, made on first sight.
func (s *Server) take(id string) *take {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.takes[id]; t != nil {
		return t
	}
	if len(s.takes) >= maxTakes {
		for k, t := range s.takes {
			// TryLock: an entry in use is not over, and waiting for it here would hold up every route.
			if t.mu.TryLock() {
				if t.final {
					delete(s.takes, k)
				}
				t.mu.Unlock()
			}
		}
	}
	t := &take{}
	s.takes[id] = t
	return t
}

func (s *Server) forget(id string, t *take) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.takes[id] == t {
		delete(s.takes, id)
	}
}

// refresh reads what the service logged since the last call and returns the take as it stands. One reader per take
// at a time: two polls must not apply the same events twice.
func (s *Server) refresh(ctx context.Context, id string) (workerapi.Take, error) {
	t := s.take(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.final {
		if err := s.read(ctx, id, t); err != nil {
			var up *upstreamError
			if errors.As(err, &up) && up.status == http.StatusNotFound {
				s.forget(id, t)
			}
			return workerapi.Take{}, err
		}
		if !t.final {
			// Under t.mu, as forget above: mu is only ever taken after a take's lock, never held while waiting for one.
			s.adopt(id)
		}
	}
	out := workerapi.Take{ID: id, Status: t.status, Seed: t.seed, Plan: t.plan, Seconds: t.secs}
	switch {
	case t.status == workerapi.StatusRunning:
		out.Stage, out.Fraction = t.stage, t.frac
	case t.status == workerapi.StatusFailed:
		out.Error = t.errMsg
	case s.encoding(id):
		out.Stage = workerapi.StagePolish
	}
	return out, nil
}

// read applies the events after t.cursor, page by page until the log is drained.
func (s *Server) read(ctx context.Context, id string, t *take) error {
	if !t.seeded {
		// A take this process did not start (or started before a restart): its seed is in the song object.
		sg, err := s.music.session(ctx, id)
		if err != nil {
			return err
		}
		t.seeded, t.seed = true, sg.Options.Seed
	}
	for {
		page, err := s.music.events(ctx, id, t.cursor)
		if err != nil {
			return err
		}
		before := t.cursor
		for _, e := range page.Events {
			t.apply(e)
		}
		// A full page that does not move the cursor would never end; the service does not send one, a fake might.
		if len(page.Events) == pageSize && t.cursor > before {
			continue
		}
		t.status = mapStatus(page.Status)
		t.final = final(t.status)
		t.frac = 0
		if p := page.Progress; p != nil {
			// Every stage the snapshot counts (first_window, music, dit) is part of making the music.
			t.stage = workerapi.StageMusic
			if p.Total != nil && *p.Total > 0 {
				t.frac = math.Max(0, math.Min(1, p.Current / *p.Total))
			}
		}
		if t.final && t.status == workerapi.StatusFailed && t.errMsg == "" {
			t.errMsg = "the music service gave no reason"
		}
		return nil
	}
}

// apply folds one event into the take. Unknown kinds are skipped, as the service's docs ask.
func (t *take) apply(e event) {
	if e.Seq > t.cursor {
		t.cursor = e.Seq
	}
	switch e.Event {
	case "metadata":
		if e.Metadata != nil {
			t.plan = &workerapi.Plan{
				BPM:      int(math.Round(number(e.Metadata["bpm"]))),
				Keyscale: text(e.Metadata["keyscale"]),
				Beats:    int(math.Round(number(e.Metadata["timesignature"]))),
				Seconds:  number(e.Metadata["duration"]),
				Language: text(e.Metadata["language"]),
				Caption:  text(e.Metadata["caption"]),
			}
		}
	case "lm_progress":
		if e.Stage == "music" {
			t.stage = workerapi.StageMusic
		} else { // plan, and the score written between plan and music
			t.stage = workerapi.StagePlan
		}
	case "dit", "decoder", "first_pcm":
		t.stage = workerapi.StageMusic
	case "audio":
		t.stage = workerapi.StageMusic
		t.secs = e.End / sampleRate
	case "error":
		t.errMsg = e.Message
	}
}

// number reads a plan value the service sends as a number, or as text when it passes a user's input through.
func number(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0
		}
		return f
	}
	return 0
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}
