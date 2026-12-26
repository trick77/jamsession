package render

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// Takes per recording.
const (
	DefaultCount = 3
	MaxCount     = 8
)

// audioDir is where the takes' files live, below the data directory. Stored names start with it.
const audioDir = "audio"

// Errors of Record.
var (
	// ErrNoStyle is a recording asked for without a style: the worker needs to know how the song sounds.
	ErrNoStyle = errors.New("render: a recording needs a style")
	// ErrCount is a number of takes outside 1 to MaxCount.
	ErrCount = errors.New("render: between 1 and 8 takes")
)

// Errors of Retake: the api's own, so a caller that knows only the api.Recorder tells them apart with errors.Is.
var (
	// ErrNoTake is a take nothing can be recorded on from: not the song's, not finished, or without audio.
	ErrNoTake = api.ErrNoTake
	// ErrOutside is a point to record on from that does not lie inside the take.
	ErrOutside = api.ErrOutside
	// ErrNoRetake is a retake of a take whose music model, or the one loaded now, cannot record on from a point.
	ErrNoRetake = api.ErrNoRetake
)

// retakeModel is in the name of the only music model whose takes the service records on from, lower case.
const retakeModel = "flash"

// retakes reports whether the music model of that name can record on from a point.
func retakes(model string) bool {
	return strings.Contains(strings.ToLower(model), retakeModel)
}

// pauseFirst is in the music service's 400 for a retake asked while something else renders on the Mac.
const pauseFirst = "Pause the running version first"

// occupied reports whether err is the music service refusing a retake only because the Mac renders something
// else: that passes, unlike its other refusals.
func occupied(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Code == http.StatusBadRequest && strings.Contains(se.Message, pauseFirst)
}

// errNoSource is a recording "from here on" whose take is gone, or was never the worker's.
var errNoSource = errors.New("the take to record on from is gone")

// Why a take leads its recording, for the reader.
const (
	reasonWhole = "sings all of the lyrics"
	reasonMost  = "sings the most of the lyrics"
	// wholeFidelity is from where on a take counts as singing all of the text: the share is a rounded float.
	wholeFidelity = 0.995
)

// errEmptyAudio is a finished take whose file came without a byte: nothing a retry would change.
var errEmptyAudio = errors.New("the worker sent an empty file")

// localError is a download that failed on this side: the disk, not the worker. Waiting for the Mac does not mend
// it.
type localError struct{ err error }

func (e *localError) Error() string { return e.err.Error() }
func (e *localError) Unwrap() error { return e.err }

// diskWriter writes a download to its file and keeps the file's own error, so a full disk can be told from a
// connection that broke: the copy reports both alike.
type diskWriter struct {
	f   *os.File
	err error
}

func (d *diskWriter) Write(p []byte) (int, error) {
	n, err := d.f.Write(p)
	if err != nil {
		d.err = err
	}
	return n, err
}

// Store is what the queue needs of the database; *store.Store has it.
type Store interface {
	Song(ctx context.Context, id string) (store.Song, error)
	Lyrics(ctx context.Context, id string) (store.Lyrics, error)
	Style(ctx context.Context, id string) (store.Style, error)
	Tune(ctx context.Context, id string) (store.Tune, error)
	AddItem(ctx context.Context, it store.Item) (store.Item, error)
	AddRecording(ctx context.Context, songID, lyricsID, styleID string, seeds []int64) (store.Recording, error)
	AddRetake(ctx context.Context, songID, lyricsID, styleID, sourceTakeID string, keepSeconds float64, seeds []int64) (store.Recording, error)
	Recording(ctx context.Context, id string) (store.Recording, error)
	ClaimRecording(ctx context.Context) (store.Recording, bool, error)
	RunningRecordings(ctx context.Context) ([]store.Recording, error)
	OpenRecordings(ctx context.Context) (int, error)
	FinishRecording(ctx context.Context, id, status, errText string) error
	CancelRecordings(ctx context.Context, songID string) ([]store.Recording, error)
	SetRecordingModel(ctx context.Context, id, model string) error
	UpdateTake(ctx context.Context, t store.Take) error
	SetSeed(ctx context.Context, takeID string, seed int64) error
	LeadTake(ctx context.Context, recordingID, takeID string) error
	MoveLead(ctx context.Context, recordingID, takeID string) (bool, error)
	Take(ctx context.Context, id string) (store.Take, error)
	QueueAlign(ctx context.Context, takeID string) error
	ClaimAlign(ctx context.Context) (store.Take, bool, error)
	RequeueAligns(ctx context.Context) error
	SetLines(ctx context.Context, takeID string, lines []store.Line, fidelity, extra float64) error
	FailAlign(ctx context.Context, takeID string) error
	SetReasons(ctx context.Context, reasons map[string]string) error
}

// Worker is the worker on the Mac; *Client has it.
type Worker interface {
	Info(ctx context.Context) (workerapi.Info, error)
	Record(ctx context.Context, req workerapi.RecordRequest) ([]workerapi.Take, error)
	Retake(ctx context.Context, id string, req workerapi.RetakeRequest) ([]workerapi.Take, error)
	Lines(ctx context.Context, id string, req workerapi.AlignRequest) (workerapi.Alignment, error)
	Take(ctx context.Context, id string) (workerapi.Take, error)
	Stop(ctx context.Context, id string) (workerapi.Take, error)
	Audio(ctx context.Context, id string, dst io.Writer) error
}

// Options is the queue's timing. A zero field takes its default.
type Options struct {
	// PollInterval is the pause between two looks at the running takes; 2 s.
	PollInterval time.Duration
	// RetryMin and RetryMax bound the pause before asking a worker again that did not answer or was not ready: it
	// doubles from RetryMin to RetryMax; 2 s and 30 s.
	RetryMin time.Duration
	RetryMax time.Duration
	// CallTimeout bounds one JSON call to the worker; 30 s.
	CallTimeout time.Duration
	// AudioTimeout bounds the download of one take; 10 min.
	AudioTimeout time.Duration
	// LinesTimeout bounds listening for one take's lines: the call lasts as long as the listening; 20 min.
	LinesTimeout time.Duration
	// StopTimeout bounds stopping a cancelled song's takes, all together: Cancel answers a request; 5 s.
	StopTimeout time.Duration
	// StatusTimeout bounds the worker's answer to Status, StatusTTL is how long that answer is reused; 2 s and 3 s.
	StatusTimeout time.Duration
	StatusTTL     time.Duration
	// MaxTries is how often in a row a take may fail for a reason that waiting for the Mac does not mend (the
	// worker answers with an error other than 503, the file cannot be written here) before it is given up; 5. The
	// queue works one recording at a time: without the bound such a take would hold up every recording after it.
	MaxTries int
	// ShutdownGrace is how long a request to record may still wait for its answer once the queue is told to stop:
	// the answer carries the ids of takes the worker has started by then; 5 s.
	ShutdownGrace time.Duration
}

func (o Options) withDefaults() Options {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.PollInterval, 2*time.Second)
	def(&o.RetryMin, 2*time.Second)
	def(&o.RetryMax, 30*time.Second)
	def(&o.CallTimeout, 30*time.Second)
	def(&o.AudioTimeout, 10*time.Minute)
	def(&o.LinesTimeout, 20*time.Minute)
	def(&o.StopTimeout, 5*time.Second)
	def(&o.StatusTimeout, 2*time.Second)
	def(&o.StatusTTL, 3*time.Second)
	def(&o.ShutdownGrace, 5*time.Second)
	if o.MaxTries <= 0 {
		o.MaxTries = 5
	}
	if o.RetryMax < o.RetryMin {
		o.RetryMax = o.RetryMin
	}
	return o
}

// Queue is the recording queue: an api.Recorder whose Run loop works the recordings off, one at a time.
type Queue struct {
	st      Store
	w       Worker
	n       api.Notifier
	dataDir string
	log     *slog.Logger
	o       Options
	now     func() time.Time

	// wake holds at most one token: a recording may have become ready to start since the loop last looked.
	wake chan struct{}
	// alignWake is the same for the listening: a take was queued for it, or a recording ended that it waited for.
	alignWake chan struct{}

	mu sync.Mutex
	// current is the recording the loop works on, interrupt what makes it look at its status now.
	current   string
	interrupt context.CancelFunc

	statusMu sync.Mutex
	statusAt time.Time
	status   api.Status
}

// New returns a queue over st that records at w and keeps the audio below dataDir. Run works it off.
func New(st Store, w Worker, n api.Notifier, dataDir string, log *slog.Logger, o Options) *Queue {
	return &Queue{st: st, w: w, n: n, dataDir: dataDir, log: log, o: o.withDefaults(), now: time.Now,
		wake: make(chan struct{}, 1), alignWake: make(chan struct{}, 1)}
}

// Record queues count takes of the song (0 means DefaultCount) and puts the recording's card into the thread.
// lyricsID may be empty for an instrumental. A version that is not the song's is store.ErrNotFound.
func (q *Queue) Record(ctx context.Context, songID, lyricsID, styleID string, count int) (string, error) {
	if count == 0 {
		count = DefaultCount
	}
	if count < 1 || count > MaxCount {
		return "", ErrCount
	}
	if styleID == "" {
		return "", ErrNoStyle
	}
	style, err := q.st.Style(ctx, styleID)
	if err != nil {
		return "", err
	}
	if style.SongID != songID {
		return "", store.ErrNotFound
	}
	if lyricsID != "" {
		lyrics, err := q.st.Lyrics(ctx, lyricsID)
		if err != nil {
			return "", err
		}
		if lyrics.SongID != songID {
			return "", store.ErrNotFound
		}
	}
	// Seeds of 0: the worker draws them, and reports each with its take.
	rec, err := q.st.AddRecording(ctx, songID, lyricsID, styleID, make([]int64, count))
	if err != nil {
		return "", err
	}
	return q.announce(ctx, rec)
}

// Retake queues a take that keeps the first seconds of that take and records the rest again, from the versions the
// take was recorded from, and puts the recording's card into the thread. Always one take, whatever count says: the
// music service refuses a second retake while the first renders. ErrNoTake when the take is not a finished one of
// the song, ErrOutside when seconds does not lie inside it, ErrNoRetake when the music model that recorded the take
// or the one loaded now cannot do it.
func (q *Queue) Retake(ctx context.Context, songID, takeID string, seconds float64, _ int) (string, error) {
	take, err := q.st.Take(ctx, takeID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNoTake
	}
	if err != nil {
		return "", err
	}
	// Without the worker's id there is nothing at the Mac to record on from.
	if take.SongID != songID || take.Status != store.TakeDone || take.Audio == "" || take.WorkerRef == "" {
		return "", ErrNoTake
	}
	if math.IsNaN(seconds) || seconds <= 0 || seconds >= take.Seconds {
		return "", ErrOutside
	}
	from, err := q.st.Recording(ctx, take.RecordingID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNoTake
	}
	if err != nil {
		return "", err
	}
	// Said now where it is known, instead of by a recording that fails later. The model that recorded the take
	// decides first: the service continues only its own takes, whatever is loaded by now. A take from before that
	// was stored leaves it to the loaded model alone.
	if from.Model != "" && !retakes(from.Model) {
		return "", ErrNoRetake
	}
	// The loaded model has to do the recording. A Mac that does not answer leaves it open: the recording waits for
	// it, and the worker refuses it then if it must.
	if model := q.workerStatus(ctx).Model; model != "" && !retakes(model) {
		return "", ErrNoRetake
	}
	rec, err := q.st.AddRetake(ctx, songID, from.LyricsID, from.StyleID, takeID, seconds, make([]int64, 1))
	if errors.Is(err, store.ErrNotFound) {
		// Deleted since it was read.
		return "", ErrNoTake
	}
	if err != nil {
		return "", err
	}
	return q.announce(ctx, rec)
}

// announce puts a queued recording's card into the thread and wakes the loop.
func (q *Queue) announce(ctx context.Context, rec store.Recording) (string, error) {
	songID := rec.SongID
	if _, err := q.st.AddItem(ctx, store.Item{SongID: songID, Kind: store.ItemRecording, Ref: rec.ID}); err != nil {
		// Without its card nobody would see the recording, or could cancel it.
		if ferr := q.st.FinishRecording(context.WithoutCancel(ctx), rec.ID, store.RecordingFailed, "no card: "+err.Error()); ferr != nil {
			q.log.ErrorContext(ctx, "recording without a card left queued", "recording", rec.ID, logging.Err(ferr))
		}
		return "", err
	}
	q.n.Changed(songID)
	q.Wake()
	return rec.ID, nil
}

// Wake makes the loop look for a recording that can start: one was queued, or the tune one waited for is no longer
// listened to.
func (q *Queue) Wake() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Cancel stops the song's queued and running recordings, and their takes at the worker as far as it answers.
func (q *Queue) Cancel(ctx context.Context, songID string) error {
	recs, err := q.st.CancelRecordings(ctx, songID)
	if err != nil {
		return err
	}
	if len(recs) == 0 {
		return nil
	}
	q.mu.Lock()
	for _, r := range recs {
		if r.ID == q.current {
			q.interrupt()
		}
	}
	q.mu.Unlock()
	// The page learns of the cancel before the worker does: a sleeping Mac must not hold it back.
	q.n.Changed(songID)
	// Their takes are over now: those already listened to have nothing left to wait for.
	for _, r := range recs {
		changed, err := q.rank(context.WithoutCancel(ctx), r.ID)
		if err != nil {
			q.log.ErrorContext(ctx, "say which take leads", "recording", r.ID, logging.Err(err))
		}
		if changed {
			q.n.Changed(songID)
		}
	}

	// The caller going away must not leave the Mac recording.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), q.o.StopTimeout)
	defer cancel()
	for _, r := range recs {
		q.stop(sctx, r.Takes)
	}
	return nil
}

// stop ends the takes the worker may still be recording. Best effort: a worker that does not answer has either
// nothing running or finishes takes nobody fetches.
func (q *Queue) stop(ctx context.Context, takes []store.Take) {
	for _, t := range takes {
		if t.WorkerRef == "" || !open(t) {
			continue
		}
		if _, err := q.w.Stop(ctx, t.WorkerRef); err != nil {
			q.log.InfoContext(ctx, "take not stopped at the worker", "take", t.ID, logging.Err(err))
		}
	}
}

// Status says whether the worker answers and how much waits. The worker's answer is reused for StatusTTL, so a
// page full of status calls asks the Mac once.
func (q *Queue) Status(ctx context.Context) api.Status {
	st := q.workerStatus(ctx)
	n, err := q.st.OpenRecordings(ctx)
	if err != nil {
		q.log.ErrorContext(ctx, "count open recordings", logging.Err(err))
	}
	st.Waiting = n
	return st
}

func (q *Queue) workerStatus(ctx context.Context) api.Status {
	// Held across the call: callers that arrive meanwhile wait for the one answer instead of asking too.
	q.statusMu.Lock()
	defer q.statusMu.Unlock()
	if !q.statusAt.IsZero() && q.now().Sub(q.statusAt) < q.o.StatusTTL {
		return q.status
	}
	ictx, cancel := context.WithTimeout(ctx, q.o.StatusTimeout)
	defer cancel()
	info, err := q.w.Info(ictx)
	var st api.Status
	var se *StatusError
	switch {
	case errors.As(err, &se):
		// Something answers on the Mac, just not with an Info: the worker is up, its music service is not.
		st.Worker = api.WorkerLoading
	case err != nil:
		st.Worker = api.WorkerAway
	case !info.Ready:
		st = api.Status{Worker: api.WorkerLoading, Model: info.Model, Tunes: info.Tunes}
	case info.Busy:
		st = api.Status{Worker: api.WorkerBusy, Model: info.Model, Tunes: info.Tunes}
	default:
		st = api.Status{Worker: api.WorkerReady, Model: info.Model, Tunes: info.Tunes}
	}
	// A caller that left says nothing about the worker: do not keep "away" for the next one.
	if ctx.Err() == nil {
		q.status, q.statusAt = st, q.now()
	}
	return st
}

// Run works the queue off, one recording at a time and the oldest first, until ctx ends. It then returns nil and
// leaves a running recording as it is: the next Run picks it up and follows the takes the worker already has.
func (q *Queue) Run(ctx context.Context) error {
	q.sweep()
	retry := q.backoff()
	var resume []store.Recording
	for {
		var err error
		if resume, err = q.st.RunningRecordings(ctx); err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil //nolint:nilerr // shutting down is not a failure of the queue
		}
		q.log.ErrorContext(ctx, "list running recordings", logging.Err(err))
		if !sleep(ctx, retry.next()) {
			return nil
		}
	}
	for _, rec := range resume {
		q.work(ctx, rec.ID)
	}
	// The listening for lines runs from here on, between the recordings: it never holds one up, and it starts
	// only now because what was picked up above may still have been rendering.
	listened := make(chan struct{})
	go func() {
		defer close(listened)
		q.listen(ctx)
	}()
	defer func() { <-listened }()
	retry.reset()
	for ctx.Err() == nil {
		rec, ok, err := q.st.ClaimRecording(ctx)
		switch {
		case ctx.Err() != nil:
		case err != nil:
			q.log.ErrorContext(ctx, "claim a recording", logging.Err(err))
			sleep(ctx, retry.next())
		case ok:
			retry.reset()
			q.work(ctx, rec.ID)
		default:
			retry.reset()
			select {
			case <-ctx.Done():
			case <-q.wake:
			}
		}
	}
	return nil
}

// sweep removes downloads a crash left half-written.
func (q *Queue) sweep() {
	parts, _ := filepath.Glob(filepath.Join(q.dataDir, audioDir, "*.part"))
	for _, p := range parts {
		_ = os.Remove(p)
	}
}

// work follows one running recording to its end: done, failed, cancelled by somebody else, or ctx over. Every
// round reads the recording again, so a restart, a cancel and a rating written meanwhile are all just the state
// it finds.
func (q *Queue) work(ctx context.Context, id string) {
	// wctx ends early when the recording is cancelled, so a wait or a download does not sit it out.
	wctx, interrupt := context.WithCancel(ctx)
	defer interrupt()
	q.mu.Lock()
	q.current, q.interrupt = id, interrupt
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		q.current, q.interrupt = "", nil
		q.mu.Unlock()
		// The Mac renders nothing of ours any more: the takes that waited for that are listened to now.
		q.wakeListening()
	}()

	log := q.log.With("recording", id)
	retry := q.backoff()
	// tries counts, per take, the failures in a row that waiting does not mend; sendTries is the request's own.
	// In memory only: a restart gives every take its tries again.
	tries := map[string]int{}
	// known are the takes as last read, with the worker's ids: what is left to stop them by once the rows are gone.
	var known []store.Take
	for wctx.Err() == nil {
		rec, err := q.st.Recording(wctx, id)
		// A recording without takes is one caught halfway into the delete: the read fetches the takes after the
		// recording, and none is ever queued without a take.
		if errors.Is(err, store.ErrNotFound) || (err == nil && len(rec.Takes) == 0) {
			// The song was deleted under the recording, which nobody cancelled: its takes would run on at the Mac
			// for nothing.
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), q.o.StopTimeout)
			q.stop(sctx, known)
			cancel()
			return
		}
		if err != nil {
			if wctx.Err() == nil {
				log.ErrorContext(ctx, "read the recording", logging.Err(err))
				sleep(wctx, retry.next())
			}
			continue
		}
		if rec.Status != store.RecordingRunning {
			return // cancelled: whoever cancelled it stopped its takes
		}
		known = rec.Takes

		var unsent, running []store.Take
		for _, t := range rec.Takes {
			switch {
			case !open(t):
			case t.WorkerRef == "":
				unsent = append(unsent, t)
			default:
				running = append(running, t)
			}
		}
		switch {
		case len(unsent) > 0:
			// Also after a restart: only the takes the worker never got are asked for again.
			out, sent := q.send(ctx, wctx, log, rec, unsent, &retry, tries)
			if out == stopped {
				return
			}
			// Until the next read these ids are nowhere else in this loop.
			known = append(known, sent...)
		case len(running) > 0:
			changed, reached, final := false, false, 0
			for _, t := range running {
				p := q.poll(wctx, log, rec, t)
				switch {
				case p.fault != nil:
					tries[t.ID]++
					if tries[t.ID] >= q.o.MaxTries && q.giveUp(wctx, log, t, p, tries[t.ID]) {
						p.changed, p.final = true, true
					}
				case p.reached:
					delete(tries, t.ID)
				}
				changed, reached = changed || p.changed, reached || p.reached
				if p.final {
					final++
				}
			}
			if changed {
				q.n.Changed(rec.SongID)
			}
			switch {
			case final == len(running):
				// Nothing left to wait for: finish in the next round, now.
			case reached:
				retry.reset()
				sleep(wctx, q.o.PollInterval)
			default:
				sleep(wctx, retry.next())
			}
		default:
			if err := q.finish(wctx, rec); err != nil {
				if wctx.Err() == nil {
					log.ErrorContext(ctx, "finish the recording", logging.Err(err))
					sleep(wctx, retry.next())
				}
				continue
			}
			return
		}
	}
}

// outcome of a step of work.
type outcome int

const (
	goOn outcome = iota
	stopped
)

// sendTries is the key of the request's failures among the takes' in work's count; no take has an empty id.
const sendTries = ""

// gaveUp is the reason of a take given up after n tries.
func gaveUp(n int, err error) string {
	return fmt.Sprintf("given up after %d tries: %v", n, err)
}

// send asks the worker for the takes it does not have yet, and returns those it started. A worker that is away or
// not ready is asked again after a pause, for as long as the recording is wanted; one that refuses the request
// fails those takes, and so does one that keeps answering with another error.
func (q *Queue) send(ctx, wctx context.Context, log *slog.Logger, rec store.Recording, unsent []store.Take, retry *backoff, tries map[string]int) (outcome, []store.Take) {
	// The same takes are asked for under the same name, also after a restart: a worker that started them and
	// whose answer was lost answers again instead of recording them twice. Takes are stored in order, so the first
	// one without an id names the rest.
	key := rec.ID + "/" + unsent[0].ID
	ask, err := q.prepare(wctx, rec, unsent, key)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, ErrNoStyle) || errors.Is(err, errNoSource) {
		q.failTakes(wctx, log, unsent, "nothing to record from: "+err.Error())
		return goOn, nil
	}
	if err != nil {
		if wctx.Err() == nil {
			log.ErrorContext(ctx, "read what to record", logging.Err(err))
			sleep(wctx, retry.next())
		}
		return goOn, nil
	}

	started, err := q.record(ctx, ask)
	if err != nil {
		reason := ""
		switch {
		case occupied(err):
			// Waited for like a busy worker, for as long as the recording is wanted.
		case refused(err):
			log.WarnContext(ctx, "the worker refused the recording", logging.Err(err))
			reason = err.Error()
		case !away(err):
			tries[sendTries]++
			if n := tries[sendTries]; n >= q.o.MaxTries {
				log.WarnContext(ctx, "the worker keeps failing the recording, giving up", "tries", n, logging.Err(err))
				reason = gaveUp(n, err)
			}
		}
		if reason != "" {
			q.failTakes(wctx, log, unsent, reason)
			return goOn, nil
		}
		if ctx.Err() == nil {
			log.InfoContext(ctx, "the worker is not ready, asking again", logging.Err(err))
			sleep(wctx, retry.next())
		}
		return goOn, nil
	}
	delete(tries, sendTries)
	retry.reset()

	sent := make([]store.Take, 0, len(unsent))
	for i, t := range unsent {
		if i >= len(started) || started[i].ID == "" {
			t.Status, t.Error = store.TakeFailed, "the worker started fewer takes than asked for"
		} else {
			apply(&t, started[i])
			t.WorkerRef = started[i].ID
			sent = append(sent, t)
		}
		// Stored whatever happens meanwhile: an id lost to a cancel or a shutdown is a take nobody can stop or
		// follow, and the next start would ask for it a second time.
		sctx := context.WithoutCancel(ctx)
		if err := q.st.UpdateTake(sctx, t); err != nil && !errors.Is(err, store.ErrNotFound) {
			log.ErrorContext(ctx, "store the worker's take", "take", t.ID, logging.Err(err))
		}
		if i < len(started) && started[i].Seed != 0 {
			_ = q.st.SetSeed(sctx, t.ID, started[i].Seed)
		}
	}
	// Whether a take can be recorded on from later is a question of the model that records it now. After the ids,
	// which must not wait for another call; a worker that does not say leaves it open, for the next send to ask.
	if rec.Model == "" && len(sent) > 0 {
		sctx := context.WithoutCancel(ctx)
		if model := q.loaded(sctx); model != "" {
			if err := q.st.SetRecordingModel(sctx, rec.ID, model); err != nil && !errors.Is(err, store.ErrNotFound) {
				log.ErrorContext(ctx, "store the music model", logging.Err(err))
			}
		}
	}

	// A cancel that came while the worker was asked found no takes to stop: they are stopped here.
	cur, err := q.st.Recording(context.WithoutCancel(ctx), rec.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && cur.Status != store.RecordingRunning) {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), q.o.StopTimeout)
		defer cancel()
		q.stop(sctx, sent)
		return stopped, nil
	}
	q.n.Changed(rec.SongID)
	return goOn, sent
}

// record asks the worker for takes. The call is bound to neither a cancel nor, at once, a shutdown: cut short
// after the worker took it, it would lose the ids of takes that then run with nobody to follow or stop them. A
// shutdown leaves it ShutdownGrace for the answer, so a Mac that is away does not hold the process.
func (q *Queue) record(ctx context.Context, ask asker) ([]workerapi.Take, error) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), q.o.CallTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		t := time.NewTimer(q.o.ShutdownGrace)
		defer t.Stop()
		select {
		case <-cctx.Done():
		case <-t.C:
			cancel()
		}
	})
	defer stop()
	return ask(cctx)
}

// loaded asks the worker which music model it has loaded; empty when it does not say. Not Status's answer, which
// may be seconds old: this is stored for good.
func (q *Queue) loaded(ctx context.Context) string {
	cctx, cancel := context.WithTimeout(ctx, q.o.StatusTimeout)
	defer cancel()
	info, err := q.w.Info(cctx)
	if err != nil {
		return ""
	}
	return info.Model
}

// asker asks the worker for a recording's takes.
type asker func(ctx context.Context) ([]workerapi.Take, error)

// prepare builds the request for the takes the worker does not have yet: a recording from scratch, or one that
// records on from a take the worker still has.
func (q *Queue) prepare(ctx context.Context, rec store.Recording, unsent []store.Take, key string) (asker, error) {
	if rec.SourceTakeID == "" {
		req, err := q.request(ctx, rec, len(unsent))
		if err != nil {
			return nil, err
		}
		req.Key = key
		return func(ctx context.Context) ([]workerapi.Take, error) { return q.w.Record(ctx, req) }, nil
	}
	src, err := q.st.Take(ctx, rec.SourceTakeID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNoSource
	}
	if err != nil {
		return nil, err
	}
	if src.WorkerRef == "" {
		return nil, errNoSource
	}
	// The seed is 0 unless somebody stored one: the worker draws it then, as for a recording from scratch.
	req := workerapi.RetakeRequest{Seconds: rec.KeepSeconds, Seed: unsent[0].Seed, Count: len(unsent), Key: key}
	return func(ctx context.Context) ([]workerapi.Take, error) { return q.w.Retake(ctx, src.WorkerRef, req) }, nil
}

// request builds what the worker is asked from the recording's versions.
func (q *Queue) request(ctx context.Context, rec store.Recording, count int) (workerapi.RecordRequest, error) {
	style, err := q.st.Style(ctx, rec.StyleID)
	if err != nil {
		return workerapi.RecordRequest{}, err
	}
	req := workerapi.RecordRequest{
		Caption:  style.Caption,
		Seconds:  style.Seconds,
		BPM:      style.BPM,
		Keyscale: style.Keyscale,
		Beats:    style.Beats,
		Count:    count,
	}
	if strings.TrimSpace(req.Caption) == "" {
		// The summary is written for the reader, but it does say how the song sounds.
		req.Caption = style.Summary
	}
	if strings.TrimSpace(req.Caption) == "" {
		return workerapi.RecordRequest{}, ErrNoStyle
	}
	if rec.LyricsID != "" {
		lyrics, err := q.st.Lyrics(ctx, rec.LyricsID)
		if err != nil {
			return workerapi.RecordRequest{}, err
		}
		req.Lyrics, req.Language = lyrics.Body, lyrics.Language
	}
	if rec.TuneID != "" {
		// A claimed recording's tune has been listened to.
		tune, err := q.st.Tune(ctx, rec.TuneID)
		if err != nil {
			return workerapi.RecordRequest{}, err
		}
		req.Score, req.Octaves = tune.Score, rec.TuneOctaves
		if tune.Seconds > 0 {
			// Whatever the style names: a shorter take stops in the middle of the melody, and the lyrics were written
			// for all of it. Left open, the music model picks a length of its own.
			req.Seconds = min(int(math.Ceil(tune.Seconds)), workerapi.MaxTuneSeconds)
		}
	}
	return req, nil
}

func (q *Queue) failTakes(ctx context.Context, log *slog.Logger, takes []store.Take, reason string) {
	for _, t := range takes {
		t.Status, t.Error = store.TakeFailed, reason
		if err := q.st.UpdateTake(ctx, t); err != nil && !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			log.ErrorContext(ctx, "fail the take", "take", t.ID, logging.Err(err))
		}
	}
}

// open reports whether a take may still change.
func open(t store.Take) bool {
	return t.Status == store.TakeQueued || t.Status == store.TakeRunning
}

// apply copies what the worker says about a take that is not over yet.
func apply(t *store.Take, wt workerapi.Take) {
	if wt.Status == workerapi.StatusRunning {
		t.Status = store.TakeRunning
	}
	t.Stage, t.Fraction = wt.Stage, wt.Fraction
	if wt.Seconds > 0 {
		t.Seconds = wt.Seconds
	}
	if wt.Plan != nil {
		if b, err := json.Marshal(wt.Plan); err == nil {
			t.Plan = string(b)
		}
	}
}

// polled is what one look at a take brought.
type polled struct {
	// changed: the stored take is another now. reached: the worker was asked and the file, if due, fetched. final:
	// the take will not change any more.
	changed, reached, final bool
	// fault is a failure that waiting for the Mac does not mend; asking says it came from asking about the take,
	// not from fetching its file, so the take may still be recording.
	fault  error
	asking bool
}

// poll asks the worker about one take and stores what changed.
func (q *Queue) poll(ctx context.Context, log *slog.Logger, rec store.Recording, t store.Take) polled {
	log = log.With("take", t.ID)
	cctx, cancel := context.WithTimeout(ctx, q.o.CallTimeout)
	wt, err := q.w.Take(cctx, t.WorkerRef)
	cancel()
	if err != nil && !refused(err) {
		if !away(err) {
			log.WarnContext(ctx, "the worker fails to say how the take is doing", logging.Err(err))
			return polled{fault: err, asking: true}
		}
		if ctx.Err() == nil {
			log.DebugContext(ctx, "the worker does not answer", logging.Err(err))
		}
		return polled{}
	}

	old := t
	fetched := ""
	switch {
	case err != nil:
		// The worker does not know the take any more: its music service restarted and lost it.
		t.Status, t.Error = store.TakeFailed, err.Error()
	case wt.Status == workerapi.StatusFailed:
		apply(&t, wt)
		t.Status, t.Error = store.TakeFailed, wt.Error
		if t.Error == "" {
			t.Error = "the worker failed the take"
		}
	case wt.Status == workerapi.StatusDone || wt.Status == workerapi.StatusStopped:
		apply(&t, wt)
		name, err := q.fetch(ctx, t)
		switch {
		case err == nil:
			t.Status, t.Stage, t.Fraction, t.Audio = store.TakeDone, "", 1, name
			fetched = name
		case refused(err) || errors.Is(err, errEmptyAudio):
			// A stopped take that had recorded nothing yet has no file.
			t.Status, t.Error = store.TakeFailed, wt.Status+" without audio: "+err.Error()
		default:
			if ctx.Err() == nil {
				log.WarnContext(ctx, "fetch the take's audio, trying again", logging.Err(err))
			}
			if !away(err) {
				return polled{fault: err}
			}
			return polled{}
		}
	default:
		apply(&t, wt)
	}

	changed := false
	if !reflect.DeepEqual(t, old) {
		sctx := ctx
		if fetched != "" {
			// The file is in place: a cancel or a shutdown arriving now must not leave it without the row that
			// names it, for nothing would ever remove it.
			sctx = context.WithoutCancel(ctx)
		}
		if err := q.st.UpdateTake(sctx, t); err != nil {
			if fetched != "" {
				// Whatever failed (the song deleted meanwhile, the database): no row names the file. It is fetched
				// again if the take is still wanted.
				_ = os.Remove(filepath.Join(q.dataDir, filepath.FromSlash(fetched)))
			}
			if ctx.Err() == nil && !errors.Is(err, store.ErrNotFound) {
				log.ErrorContext(ctx, "store the take", logging.Err(err))
			}
			return polled{reached: true}
		}
		changed = true
		if fetched != "" {
			q.wantLines(ctx, log, rec, t)
		}
	}
	if err == nil && wt.Seed != 0 && wt.Seed != t.Seed {
		if err := q.st.SetSeed(ctx, t.ID, wt.Seed); err == nil {
			changed = true
		}
	}
	return polled{changed: changed, reached: true, final: !open(t)}
}

// giveUp fails a take that kept failing for a reason waiting does not mend, so the recordings behind it get
// their turn; false when that could not be stored.
func (q *Queue) giveUp(ctx context.Context, log *slog.Logger, t store.Take, p polled, n int) bool {
	log.WarnContext(ctx, "giving the take up", "take", t.ID, "tries", n, logging.Err(p.fault))
	if p.asking {
		// It may still be recording, and nobody follows it from here on.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), q.o.StopTimeout)
		q.stop(sctx, []store.Take{t})
		cancel()
	}
	t.Status, t.Error = store.TakeFailed, gaveUp(n, p.fault)
	if err := q.st.UpdateTake(ctx, t); err != nil {
		if ctx.Err() == nil && !errors.Is(err, store.ErrNotFound) {
			log.ErrorContext(ctx, "fail the take", "take", t.ID, logging.Err(err))
		}
		return false
	}
	return true
}

// fetch downloads the take's MP3 and returns its name below the data directory. The file appears under that name
// only once it is whole: it is written beside it and renamed.
func (q *Queue) fetch(ctx context.Context, t store.Take) (name string, err error) {
	dir := filepath.Join(q.dataDir, audioDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", &localError{err}
	}
	f, err := os.CreateTemp(dir, t.ID+".*.part")
	if err != nil {
		return "", &localError{err}
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	actx, cancel := context.WithTimeout(ctx, q.o.AudioTimeout)
	defer cancel()
	dst := &diskWriter{f: f}
	if err := q.w.Audio(actx, t.WorkerRef, dst); err != nil {
		if dst.err != nil {
			return "", &localError{dst.err}
		}
		return "", err
	}
	info, err := f.Stat()
	if err != nil {
		return "", &localError{err}
	}
	if info.Size() == 0 {
		return "", errEmptyAudio
	}
	// Synced before the rename, or a power cut can leave the final name on empty blocks.
	if err := f.Sync(); err != nil {
		return "", &localError{err}
	}
	if err := f.Close(); err != nil {
		return "", &localError{err}
	}
	file := t.ID + ".mp3"
	if err := os.Rename(f.Name(), filepath.Join(dir, file)); err != nil {
		return "", &localError{err}
	}
	return api.AudioName(t.ID), nil
}

// finish ends a recording whose takes are all over: done when at least one has audio. A song that has no current
// take yet gets the first of them, as the queue's own pick: the ranking may still replace it (rank) until the user
// chooses a take.
func (q *Queue) finish(ctx context.Context, rec store.Recording) error {
	var first *store.Take
	var reasons []string
	for i, t := range rec.Takes {
		if t.Audio != "" {
			if first == nil {
				first = &rec.Takes[i]
			}
		} else if t.Error != "" {
			reasons = append(reasons, t.Error)
		}
	}
	if first == nil {
		reason := "no take has audio"
		if len(reasons) > 0 {
			reason = strings.Join(reasons, "; ")
		}
		q.log.WarnContext(ctx, "recording failed", "recording", rec.ID, "reason", reason)
		if err := q.st.FinishRecording(ctx, rec.ID, store.RecordingFailed, reason); err != nil {
			return err
		}
		q.n.Changed(rec.SongID)
		return nil
	}
	song, err := q.st.Song(ctx, rec.SongID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if song.TakeID == "" {
		if err := q.st.LeadTake(ctx, rec.ID, first.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	// Before the recording ends: a failure here is tried again with the finish.
	if _, err := q.rank(ctx, rec.ID); err != nil {
		return err
	}
	if err := q.st.FinishRecording(ctx, rec.ID, store.RecordingDone, ""); err != nil {
		return err
	}
	q.n.Changed(rec.SongID)
	return nil
}

// backoff is the pause before the next try, doubling from min to max.
type backoff struct {
	min, max, cur time.Duration
}

func (q *Queue) backoff() backoff {
	return backoff{min: q.o.RetryMin, max: q.o.RetryMax}
}

func (b *backoff) next() time.Duration {
	d := max(b.cur, b.min)
	b.cur = min(d*2, b.max)
	return d
}

func (b *backoff) reset() { b.cur = 0 }

// sleep waits d or until ctx ends; false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
