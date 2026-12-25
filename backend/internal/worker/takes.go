package worker

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// maxTakes bounds the cache; past it, takes that are over are forgotten (the service still knows them).
const maxTakes = 1024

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
	if !httpx.DecodeJSON(w, r, &req, 64<<10) { // the service's own limit for a request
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
	}
	if err := s.hold(); err != nil {
		if errors.Is(err, errLocked) {
			httpx.WriteError(w, http.StatusServiceUnavailable, "the Mac is busy with another render")
			return
		}
		httpx.ServerError(w, r, err, "render lock failed")
		return
	}
	in := newSong{
		Caption: req.Caption, Lyrics: req.Lyrics, Duration: req.Seconds, BPM: req.BPM, Keyscale: req.Keyscale,
		Timesignature: req.Beats, Language: req.Language, Seed: req.Seed, Batch: req.Count,
	}
	made, err := s.music.create(r.Context(), in)
	if wantsWords(err) {
		made, err = s.music.create(r.Context(), inWords(in))
	}
	if err != nil {
		s.settle(nil)
		s.fail(w, r, err)
		return
	}
	ids := made.Batch
	if len(ids) == 0 {
		ids = []string{made.ID}
	}
	out := workerapi.RecordResponse{Takes: make([]workerapi.Take, 0, len(ids))}
	for i, id := range ids {
		if !takeID.MatchString(id) {
			s.settle(nil)
			s.fail(w, r, &upstreamError{status: http.StatusBadGateway, msg: "unreadable reply"})
			return
		}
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
	httpx.WriteJSON(w, http.StatusOK, out)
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
		in.Caption = strings.TrimRight(strings.TrimSpace(in.Caption), ".,;") + ", " + strings.Join(parts, ", ") + "."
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
