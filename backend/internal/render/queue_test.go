package render

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

var (
	_ api.Recorder = (*Queue)(nil)
	_ Store        = (*store.Store)(nil)
)

// fakeWorker is a worker whose takes the test moves along by hand.
type fakeWorker struct {
	mu sync.Mutex

	info      workerapi.Info
	infoErr   error
	infoCalls int

	// recordErrs are answered to the next Record calls, one each, before any take is started.
	recordErrs []error
	// short makes Record start that many takes fewer than asked for.
	short   int
	records []workerapi.RecordRequest
	// entered receives when a Record call arrives; with gate set the call then waits for it to close.
	entered chan struct{}
	gate    chan struct{}
	// lose makes that many Record calls start their takes and then fail: the answer got lost on the way.
	lose int
	// cut makes that many Record calls start their takes and then wait until the caller gives up.
	cut int
	// byKey is the first answer to each request key: a repeated key starts nothing.
	byKey map[string][]workerapi.Take
	// recordCtx is, per answered Record call, whether its caller had given up by then.
	recordCtx []error

	takes map[string]workerapi.Take
	// takeErrs fail every poll of a take; takeSeq answers its next polls first, one entry each, nil for a poll
	// that works.
	takeErrs  map[string]error
	takeSeq   map[string][]error
	polls     map[string]int
	audio     map[string][]byte
	audioErrs map[string][]error
	// audioCalls counts the downloads per take; onAudio is called at the start of each with that count.
	audioCalls map[string]int
	onAudio    func(id string, call int)
	stops      []string
	next       int

	// retakes are the Retake calls; retakeErrs are answered to the next ones, one each.
	retakes    []retakeCall
	retakeErrs []error
	// heard are the Lines calls. Each tells linesEntered its take and then waits for one of linesReplies, or for
	// its caller to give up. listening counts the calls in flight, mostListening their peak.
	heard         []linesCall
	linesEntered  chan string
	linesReplies  chan linesReply
	listening     int
	mostListening int
}

type retakeCall struct {
	ref string
	req workerapi.RetakeRequest
}

type linesCall struct {
	ref string
	req workerapi.AlignRequest
}

type linesReply struct {
	al  workerapi.Alignment
	err error
}

func newFakeWorker() *fakeWorker {
	return &fakeWorker{
		info:       workerapi.Info{Name: "mac", Ready: true, Model: "flash"},
		entered:    make(chan struct{}, 16),
		byKey:      map[string][]workerapi.Take{},
		takes:      map[string]workerapi.Take{},
		takeErrs:   map[string]error{},
		takeSeq:    map[string][]error{},
		polls:      map[string]int{},
		audio:      map[string][]byte{},
		audioErrs:  map[string][]error{},
		audioCalls: map[string]int{},

		linesEntered: make(chan string, 16),
		linesReplies: make(chan linesReply, 16),
	}
}

func (w *fakeWorker) Retake(_ context.Context, id string, req workerapi.RetakeRequest) ([]workerapi.Take, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.retakes = append(w.retakes, retakeCall{id, req})
	if len(w.retakeErrs) > 0 {
		err := w.retakeErrs[0]
		w.retakeErrs = w.retakeErrs[1:]
		return nil, err
	}
	if _, ok := w.takes[id]; !ok {
		return nil, &StatusError{Code: 404, Message: "no such take"}
	}
	return w.begin("retake "+id+" "+req.Key, req.Count), nil
}

func (w *fakeWorker) Lines(ctx context.Context, id string, req workerapi.AlignRequest) (workerapi.Alignment, error) {
	w.mu.Lock()
	w.heard = append(w.heard, linesCall{id, req})
	w.listening++
	w.mostListening = max(w.mostListening, w.listening)
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.listening--
		w.mu.Unlock()
	}()
	w.linesEntered <- id
	select {
	case r := <-w.linesReplies:
		return r.al, r.err
	case <-ctx.Done():
		return workerapi.Alignment{}, ctx.Err()
	}
}

// begin starts count takes under that key, or answers what the key started before. Called with mu held.
func (w *fakeWorker) begin(key string, count int) []workerapi.Take {
	if out, seen := w.byKey[key]; seen && key != "" {
		return out
	}
	var out []workerapi.Take
	for range count - w.short {
		w.next++
		t := workerapi.Take{ID: fmt.Sprintf("w%d", w.next), Status: workerapi.StatusQueued, Seed: int64(1000 + w.next)}
		w.takes[t.ID] = t
		out = append(out, t)
	}
	w.byKey[key] = out
	return out
}

// retake is the i-th Retake call.
func (w *fakeWorker) retake(i int) retakeCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.retakes[i]
}

func (w *fakeWorker) retakeCalls() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.retakes)
}

// listened are the Lines calls so far.
func (w *fakeWorker) listened() []linesCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.heard)
}

func (w *fakeWorker) setInfo(change func(*workerapi.Info)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change(&w.info)
}

func (w *fakeWorker) infoCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.infoCalls
}

func (w *fakeWorker) Info(context.Context) (workerapi.Info, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.infoCalls++
	return w.info, w.infoErr
}

func (w *fakeWorker) Record(ctx context.Context, req workerapi.RecordRequest) ([]workerapi.Take, error) {
	w.mu.Lock()
	gate := w.gate
	w.mu.Unlock()
	w.entered <- struct{}{}
	if gate != nil {
		<-gate
	}
	out, cut, err := w.start(ctx, req)
	if cut {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return out, err
}

// start is the worker's side of a Record call; cut says the caller is to wait in vain for the answer.
func (w *fakeWorker) start(ctx context.Context, req workerapi.RecordRequest) (out []workerapi.Take, cut bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.records = append(w.records, req)
	w.recordCtx = append(w.recordCtx, ctx.Err())
	if len(w.recordErrs) > 0 {
		err := w.recordErrs[0]
		w.recordErrs = w.recordErrs[1:]
		return nil, false, err
	}
	out = w.begin(req.Key, req.Count)
	switch {
	case w.cut > 0:
		w.cut--
		return nil, true, nil
	case w.lose > 0:
		w.lose--
		return nil, false, errors.New("connection reset by peer")
	}
	return out, false, nil
}

func (w *fakeWorker) Take(_ context.Context, id string) (workerapi.Take, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.polls[id]++
	if seq := w.takeSeq[id]; len(seq) > 0 {
		w.takeSeq[id] = seq[1:]
		if seq[0] != nil {
			return workerapi.Take{}, seq[0]
		}
	} else if err := w.takeErrs[id]; err != nil {
		return workerapi.Take{}, err
	}
	t, ok := w.takes[id]
	if !ok {
		return workerapi.Take{}, &StatusError{Code: 404, Message: "no such take"}
	}
	return t, nil
}

func (w *fakeWorker) Stop(_ context.Context, id string) (workerapi.Take, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stops = append(w.stops, id)
	t := w.takes[id]
	t.Status = workerapi.StatusStopped
	w.takes[id] = t
	return t, nil
}

func (w *fakeWorker) Audio(_ context.Context, id string, dst io.Writer) error {
	w.mu.Lock()
	w.audioCalls[id]++
	call, hook := w.audioCalls[id], w.onAudio
	var err error
	if errs := w.audioErrs[id]; len(errs) > 0 {
		err, w.audioErrs[id] = errs[0], errs[1:]
	}
	data, ok := w.audio[id]
	w.mu.Unlock()
	if hook != nil {
		hook(id, call)
	}
	if err != nil {
		// Half a file first: a failed download must leave nothing behind.
		_, _ = dst.Write([]byte("half"))
		return err
	}
	if !ok {
		return &StatusError{Code: 404, Message: "no audio"}
	}
	_, err = dst.Write(data)
	return err
}

// set moves a take along.
func (w *fakeWorker) set(id string, change func(*workerapi.Take)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.takes[id]
	change(&t)
	w.takes[id] = t
}

// finish ends a take with that audio.
func (w *fakeWorker) finish(id, audio string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.audio[id] = []byte(audio)
	t := w.takes[id]
	t.Status, t.Seconds = workerapi.StatusDone, 180
	w.takes[id] = t
}

// request is what the i-th Record call asked for.
func (w *fakeWorker) request(i int) workerapi.RecordRequest {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.records[i]
}

func (w *fakeWorker) recordCalls() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.records)
}

func (w *fakeWorker) pollCount(id string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.polls[id]
}

func (w *fakeWorker) audioCount(id string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.audioCalls[id]
}

// started are the ids of every take the worker ever began, sorted.
func (w *fakeWorker) started() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, w.next)
	for i := 1; i <= w.next; i++ {
		out = append(out, fmt.Sprintf("w%d", i))
	}
	return out
}

// seqLeft is how many scripted polls of a take are still to come.
func (w *fakeWorker) seqLeft(id string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.takeSeq[id])
}

// hookStore is the real store with a say in the update that stores a fetched take.
type hookStore struct {
	*store.Store
	// audioUpdate is called with that update before it reaches the database; its error is the update's.
	audioUpdate func(ctx context.Context, t store.Take) error
}

func (h *hookStore) UpdateTake(ctx context.Context, t store.Take) error {
	if t.Audio != "" {
		if err := h.audioUpdate(ctx, t); err != nil {
			return err
		}
	}
	return h.Store.UpdateTake(ctx, t)
}

func (w *fakeWorker) stopped() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := slices.Clone(w.stops)
	slices.Sort(out)
	return out
}

// counter is a Notifier that counts.
type counter struct {
	mu sync.Mutex
	n  map[string]int
	// hook is called with every notification, after it was counted.
	hook func(songID string)
}

func (c *counter) Changed(songID string) {
	c.mu.Lock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	c.n[songID]++
	hook := c.hook
	c.mu.Unlock()
	if hook != nil {
		hook(songID)
	}
}

func (c *counter) count(songID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[songID]
}

// fast keeps the loop from waiting on anything but the worker.
var fast = Options{PollInterval: time.Millisecond, RetryMin: time.Millisecond, RetryMax: 2 * time.Millisecond}

type rig struct {
	t  *testing.T
	st *store.Store
	// through is the store the queue gets when a test puts something before st; o its options. Both count for
	// the queues built after they were set.
	through Store
	o       Options
	w       *fakeWorker
	n       *counter
	dir     string
	q       *Queue
	song    store.Song
	// lyrics and style are the song's versions to record from.
	lyrics store.Lyrics
	style  store.Style
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	r := &rig{t: t, st: st, o: fast, w: newFakeWorker(), n: &counter{}, dir: dir}
	r.q = r.queue()
	r.song, r.lyrics, r.style = r.newSong("Nachtzug")
	return r
}

func (r *rig) queue() *Queue {
	var st Store = r.st
	if r.through != nil {
		st = r.through
	}
	return New(st, r.w, r.n, r.dir, slog.New(slog.DiscardHandler), r.o)
}

func (r *rig) newSong(artist string) (store.Song, store.Lyrics, store.Style) {
	r.t.Helper()
	ctx := r.t.Context()
	song, err := r.st.CreateSong(ctx, artist)
	if err != nil {
		r.t.Fatal(err)
	}
	lyrics, err := r.st.AddLyrics(ctx, song.ID, "[verse]\nDer Zug rollt an", "de")
	if err != nil {
		r.t.Fatal(err)
	}
	style, err := r.st.AddStyle(ctx, store.Style{SongID: song.ID, Summary: "warm", Caption: "warm folk, brushed drums",
		BPM: 96, Keyscale: "A minor", Beats: 4, Seconds: 180})
	if err != nil {
		r.t.Fatal(err)
	}
	return song, lyrics, style
}

// run starts q's loop and returns what stops it and waits for its return.
func (r *rig) run(q *Queue) (stop func()) {
	r.t.Helper()
	cancel, done := r.start(q)
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			waittest.Done(r.t, "Run returning", done)
		})
	}
	r.t.Cleanup(stop)
	return stop
}

// start starts q's loop and returns what tells it to stop, and what closes once it has.
func (r *rig) start(q *Queue) (cancel context.CancelFunc, done <-chan struct{}) {
	r.t.Helper()
	ctx, cancel := context.WithCancel(r.t.Context())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		if err := q.Run(ctx); err != nil {
			r.t.Errorf("Run: %v", err)
		}
	}()
	r.t.Cleanup(cancel)
	return cancel, ended
}

func (r *rig) record(count int) string {
	r.t.Helper()
	id, err := r.q.Record(r.t.Context(), r.song.ID, r.lyrics.ID, r.style.ID, count)
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *rig) recording(id string) store.Recording {
	r.t.Helper()
	rec, err := r.st.Recording(r.t.Context(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return rec
}

// waitStatus waits for the recording to reach that status and returns it.
func (r *rig) waitStatus(id, status string) store.Recording {
	r.t.Helper()
	waittest.For(r.t, "recording "+status, func() bool {
		rec, err := r.st.Recording(r.t.Context(), id)
		return err == nil && rec.Status == status
	})
	return r.recording(id)
}

// waitSent waits until every take of the recording has the worker's id, and returns those ids in order.
func (r *rig) waitSent(id string) []string {
	r.t.Helper()
	var refs []string
	waittest.For(r.t, "takes sent to the worker", func() bool {
		rec, err := r.st.Recording(r.t.Context(), id)
		if err != nil {
			return false
		}
		refs = refs[:0]
		for _, t := range rec.Takes {
			if t.WorkerRef == "" {
				return false
			}
			refs = append(refs, t.WorkerRef)
		}
		return true
	})
	return refs
}

func (r *rig) currentTake() string {
	r.t.Helper()
	song, err := r.st.Song(r.t.Context(), r.song.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return song.TakeID
}

func TestRecord_ToDone(t *testing.T) {
	r := newRig(t)
	id := r.record(2)

	// The card is in the thread before anything runs.
	th, err := r.st.Thread(t.Context(), r.song.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(th.Items) != 1 || th.Items[0].Kind != store.ItemRecording || th.Items[0].Ref != id {
		t.Fatalf("thread items %+v, want one recording card for %s", th.Items, id)
	}
	if rec := r.recording(id); rec.Status != store.RecordingQueued || len(rec.Takes) != 2 || rec.Takes[0].Seed != 0 {
		t.Fatalf("queued recording %+v", rec)
	}
	if r.n.count(r.song.ID) != 1 {
		t.Fatalf("notifications after Record: %d, want 1", r.n.count(r.song.ID))
	}

	r.run(r.q)
	refs := r.waitSent(id)
	if want := []string{"w1", "w2"}; !slices.Equal(refs, want) {
		t.Fatalf("worker ids %v, want %v", refs, want)
	}
	want := workerapi.RecordRequest{Caption: "warm folk, brushed drums", Lyrics: "[verse]\nDer Zug rollt an", Seconds: 180,
		BPM: 96, Keyscale: "A minor", Beats: 4, Language: "de", Count: 2, Key: id + "/" + r.recording(id).Takes[0].ID}
	if got := r.w.request(0); got != want {
		t.Fatalf("asked the worker for %+v, want %+v", got, want)
	}

	// Progress reaches the store.
	plan := &workerapi.Plan{BPM: 96, Keyscale: "A minor", Beats: 4, Seconds: 181.5, Language: "de", Caption: "warm folk"}
	r.w.set("w1", func(wt *workerapi.Take) {
		wt.Status, wt.Stage, wt.Fraction, wt.Plan, wt.Seconds = workerapi.StatusRunning, workerapi.StageMusic, 0.5, plan, 42
	})
	var first store.Take
	waittest.For(t, "progress stored", func() bool {
		first = r.recording(id).Takes[0]
		return first.Stage == workerapi.StageMusic
	})
	if first.Status != store.TakeRunning || first.Fraction != 0.5 || first.Seconds != 42 || first.Seed != 1001 {
		t.Fatalf("running take %+v", first)
	}
	var stored workerapi.Plan
	if err := json.Unmarshal([]byte(first.Plan), &stored); err != nil || stored != *plan {
		t.Fatalf("stored plan %q (%v), want %+v", first.Plan, err, *plan)
	}

	// With nothing new from the worker the page is left alone. The polls prove the loop looked.
	waittest.For(t, "the progress notified", func() bool { return r.n.count(r.song.ID) >= 3 })
	settled := r.n.count(r.song.ID)
	if settled != 3 {
		t.Fatalf("notifications so far: %d, want 3 (queued, sent, progress)", settled)
	}
	polled := r.w.pollCount("w1")
	waittest.For(t, "three more polls", func() bool { return r.w.pollCount("w1") >= polled+3 })
	if got := r.n.count(r.song.ID); got != settled {
		t.Fatalf("notifications without a change: %d, want %d", got, settled)
	}

	r.w.finish("w2", "second take")
	r.w.finish("w1", "first take")
	rec := r.waitStatus(id, store.RecordingDone)
	for i, body := range []string{"first take", "second take"} {
		take := rec.Takes[i]
		name := "audio/" + take.ID + ".mp3"
		if take.Status != store.TakeDone || take.Audio != name || !take.HasAudio || take.Fraction != 1 || take.Seconds != 180 {
			t.Fatalf("finished take %d: %+v", i, take)
		}
		got, err := os.ReadFile(filepath.Join(r.dir, "audio", take.ID+".mp3"))
		if err != nil || string(got) != body {
			t.Fatalf("file of take %d: %q, %v; want %q", i, got, err, body)
		}
	}
	if rec.Takes[1].Seed != 1002 {
		t.Errorf("seed of the second take: %d, want the worker's 1002", rec.Takes[1].Seed)
	}
	if rec.FinishedAt.IsZero() || rec.Error != "" {
		t.Errorf("finished recording: at %v, error %q", rec.FinishedAt, rec.Error)
	}
	if got := r.currentTake(); got != rec.Takes[0].ID {
		t.Fatalf("current take %q, want the first with audio %q", got, rec.Takes[0].ID)
	}
	if n := r.w.recordCalls(); n != 1 {
		t.Fatalf("the worker was asked to record %d times, want 1", n)
	}
	if parts, _ := filepath.Glob(filepath.Join(r.dir, "audio", "*.part")); len(parts) != 0 {
		t.Fatalf("temp files left: %v", parts)
	}
	if got := r.n.count(r.song.ID); got <= settled {
		t.Fatalf("no notification for the finished takes (%d)", got)
	}

	// A later recording does not take the song's current take away.
	second := r.record(1)
	r.waitSent(second)
	r.w.finish("w3", "third take")
	r.waitStatus(second, store.RecordingDone)
	if got := r.currentTake(); got != rec.Takes[0].ID {
		t.Fatalf("current take %q after a second recording, want it kept at %q", got, rec.Takes[0].ID)
	}
}

func TestRecord_Validation(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	_, otherLyrics, otherStyle := r.newSong("Other")

	for name, tc := range map[string]struct {
		song, lyrics, style string
		count               int
		want                error
	}{
		"too many":           {r.song.ID, r.lyrics.ID, r.style.ID, 9, ErrCount},
		"negative":           {r.song.ID, r.lyrics.ID, r.style.ID, -1, ErrCount},
		"no style":           {r.song.ID, r.lyrics.ID, "", 1, ErrNoStyle},
		"unknown style":      {r.song.ID, r.lyrics.ID, "nope", 1, store.ErrNotFound},
		"another's style":    {r.song.ID, r.lyrics.ID, otherStyle.ID, 1, store.ErrNotFound},
		"unknown lyrics":     {r.song.ID, "nope", r.style.ID, 1, store.ErrNotFound},
		"another's lyrics":   {r.song.ID, otherLyrics.ID, r.style.ID, 1, store.ErrNotFound},
		"unknown song":       {"nope", "", r.style.ID, 1, store.ErrNotFound},
		"song of the others": {"nope", r.lyrics.ID, r.style.ID, 1, store.ErrNotFound},
	} {
		if _, err := r.q.Record(ctx, tc.song, tc.lyrics, tc.style, tc.count); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if n, _ := r.st.OpenRecordings(ctx); n != 0 {
		t.Fatalf("%d recordings queued by refused requests", n)
	}

	// No count means the default; no lyrics an instrumental.
	id, err := r.q.Record(ctx, r.song.ID, "", r.style.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(r.recording(id).Takes); got != DefaultCount {
		t.Fatalf("%d takes by default, want %d", got, DefaultCount)
	}
	r.run(r.q)
	r.waitSent(id)
	if got := r.w.request(0); got.Lyrics != "" || got.Language != "" || got.Count != DefaultCount || got.Caption == "" {
		t.Fatalf("instrumental request %+v", got)
	}
}

func TestRecord_CaptionFallsBackToSummary(t *testing.T) {
	r := newRig(t)
	bare, err := r.st.AddStyle(t.Context(), store.Style{SongID: r.song.ID, Summary: "slow and warm"})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := r.st.AddStyle(t.Context(), store.Style{SongID: r.song.ID})
	if err != nil {
		t.Fatal(err)
	}
	first, err := r.q.Record(t.Context(), r.song.ID, "", bare.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.q.Record(t.Context(), r.song.ID, "", empty.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	r.run(r.q)
	r.waitSent(first)
	if got := r.w.request(0).Caption; got != "slow and warm" {
		t.Fatalf("caption %q, want the summary", got)
	}
	r.w.finish("w1", "audio")
	r.waitStatus(first, store.RecordingDone)
	// A style that says nothing cannot be recorded: failed here, the worker never asked.
	rec := r.waitStatus(second, store.RecordingFailed)
	if rec.Takes[0].Status != store.TakeFailed || r.w.recordCalls() != 1 {
		t.Fatalf("take %+v, %d record calls; want it failed after 1 call", rec.Takes[0], r.w.recordCalls())
	}
}

func TestWorkerNotReady_RetriedNotFailed(t *testing.T) {
	r := newRig(t)
	// A Mac that sleeps or loads is waited for however long it takes: more often than a failing one is asked.
	r.o.MaxTries = 2
	r.q = r.queue()
	r.w.recordErrs = []error{
		&StatusError{Code: 503, Message: "the music service is loading"},
		errors.New("dial tcp: connect: no route to host"),
		&StatusError{Code: 500},
		&StatusError{Code: 503},
		errors.New("dial tcp: connect: no route to host"),
		&StatusError{Code: 503},
	}
	id := r.record(1)
	r.run(r.q)
	r.waitSent(id)
	if n := r.w.recordCalls(); n != 7 {
		t.Fatalf("record calls %d, want 6 not taken and 1 taken", n)
	}
	if rec := r.recording(id); rec.Status != store.RecordingRunning || rec.Takes[0].Status == store.TakeFailed {
		t.Fatalf("after the retries: %+v", rec)
	}
	r.w.finish("w1", "audio")
	r.waitStatus(id, store.RecordingDone)
}

func TestWorkerRefuses_Fails(t *testing.T) {
	r := newRig(t)
	r.w.recordErrs = []error{&StatusError{Code: 400, Message: "caption is required"}}
	id := r.record(2)
	r.run(r.q)
	rec := r.waitStatus(id, store.RecordingFailed)
	if !strings.Contains(rec.Error, "caption is required") {
		t.Errorf("recording error %q, want the worker's reason", rec.Error)
	}
	for _, take := range rec.Takes {
		if take.Status != store.TakeFailed || take.WorkerRef != "" {
			t.Errorf("take %+v, want failed and never sent", take)
		}
	}
	if n := r.w.recordCalls(); n != 1 {
		t.Fatalf("record calls %d, want 1: a refusal is not retried", n)
	}
	if got := r.currentTake(); got != "" {
		t.Fatalf("current take %q, want none", got)
	}

	// The queue goes on with the next recording.
	next := r.record(1)
	r.waitSent(next)
	r.w.finish("w1", "audio")
	r.waitStatus(next, store.RecordingDone)
}

func TestWorkerKeepsFailingTheRequest_GivenUp(t *testing.T) {
	r := newRig(t)
	for range 8 {
		r.w.recordErrs = append(r.w.recordErrs, &StatusError{Code: 500, Message: "encoder crashed"})
	}
	id := r.record(2)
	r.run(r.q)
	rec := r.waitStatus(id, store.RecordingFailed)
	if n := r.w.recordCalls(); n != 5 {
		t.Fatalf("record calls %d, want the 5 tries of the default", n)
	}
	if !strings.Contains(rec.Error, "given up after 5 tries") || !strings.Contains(rec.Error, "encoder crashed") {
		t.Errorf("recording error %q, want the tries and the worker's reason", rec.Error)
	}
	for _, take := range rec.Takes {
		if take.Status != store.TakeFailed || take.WorkerRef != "" {
			t.Errorf("take %+v, want failed and never sent", take)
		}
	}

	// The recording behind it gets its turn, and its own tries: three failures are left for it.
	next := r.record(1)
	r.waitSent(next)
	if n := r.w.recordCalls(); n != 9 {
		t.Fatalf("record calls %d, want 9: 3 more failures, then taken", n)
	}
	r.w.finish("w1", "audio")
	r.waitStatus(next, store.RecordingDone)
}

func TestRecordAnswerLost_NotRecordedTwice(t *testing.T) {
	r := newRig(t)
	r.w.lose = 1
	id := r.record(2)
	r.run(r.q)
	refs := r.waitSent(id)
	if want := []string{"w1", "w2"}; !slices.Equal(refs, want) {
		t.Fatalf("worker ids %v, want %v: the takes of the lost answer", refs, want)
	}
	if n := r.w.recordCalls(); n != 2 {
		t.Fatalf("record calls %d, want 2", n)
	}
	if first, again := r.w.request(0), r.w.request(1); first.Key == "" || first != again {
		t.Fatalf("asked again with %+v, want the first request %+v with its key", again, first)
	}
	if got, want := r.w.started(), []string{"w1", "w2"}; !slices.Equal(got, want) {
		t.Fatalf("the worker started %v, want %v and nothing twice", got, want)
	}
	r.w.finish("w1", "one")
	r.w.finish("w2", "two")
	r.waitStatus(id, store.RecordingDone)
}

func TestShutdown_WhileTheWorkerIsAsked_KeepsTheIDs(t *testing.T) {
	r := newRig(t)
	// Must not run out here: the answer comes.
	r.o.ShutdownGrace = time.Hour
	r.q = r.queue()
	r.w.gate = make(chan struct{})
	id := r.record(2)
	cancel, done := r.start(r.q)
	waittest.Recv(t, "the record call", r.w.entered)

	// The process is told to stop while the worker starts the takes; its answer arrives after that.
	cancel()
	close(r.w.gate)
	waittest.Done(t, "Run returning", done)

	r.w.mu.Lock()
	gaveUp := slices.Clone(r.w.recordCtx)
	r.w.mu.Unlock()
	if len(gaveUp) != 1 || gaveUp[0] != nil {
		t.Fatalf("the record call at its answer: %v, want one call still waited for", gaveUp)
	}
	rec := r.recording(id)
	if rec.Status != store.RecordingRunning || rec.Takes[0].WorkerRef != "w1" || rec.Takes[1].WorkerRef != "w2" {
		t.Fatalf("after the shutdown %+v, want it running with the worker's ids stored", rec)
	}

	// The next start follows those takes and asks for none.
	r.q = r.queue()
	r.run(r.q)
	r.w.finish("w1", "one")
	r.w.finish("w2", "two")
	r.waitStatus(id, store.RecordingDone)
	if n := r.w.recordCalls(); n != 1 {
		t.Fatalf("record calls %d across the restart, want 1", n)
	}
}

func TestShutdown_AnswerNeverComes_SameKeyAfterRestart(t *testing.T) {
	r := newRig(t)
	// Must run out: the worker took the request and never answers.
	r.o.ShutdownGrace = time.Millisecond
	r.q = r.queue()
	r.w.cut = 1
	id := r.record(2)
	stop := r.run(r.q)
	waittest.Recv(t, "the record call", r.w.entered)
	stop() // fails the test as hung if the call outlives the grace

	if rec := r.recording(id); rec.Status != store.RecordingRunning || rec.Takes[0].WorkerRef != "" {
		t.Fatalf("after the shutdown %+v, want it running with nothing known of the takes", rec)
	}
	r.q = r.queue()
	r.run(r.q)
	refs := r.waitSent(id)
	if want := []string{"w1", "w2"}; !slices.Equal(refs, want) {
		t.Fatalf("worker ids %v, want %v: the takes the worker had started", refs, want)
	}
	if first, again := r.w.request(0), r.w.request(1); first.Key == "" || first.Key != again.Key {
		t.Fatalf("keys %q and %q, want the same across the restart", first.Key, again.Key)
	}
	if got, want := r.w.started(), []string{"w1", "w2"}; !slices.Equal(got, want) {
		t.Fatalf("the worker started %v, want %v and nothing twice", got, want)
	}
}

func TestWorkerStartsFewerTakes(t *testing.T) {
	r := newRig(t)
	r.w.short = 1
	id := r.record(2)
	r.run(r.q)
	waittest.For(t, "the missing take failed", func() bool {
		return r.recording(id).Takes[1].Status == store.TakeFailed
	})
	r.w.finish("w1", "audio")
	rec := r.waitStatus(id, store.RecordingDone)
	if rec.Takes[0].Status != store.TakeDone || rec.Takes[1].WorkerRef != "" {
		t.Fatalf("takes %+v", rec.Takes)
	}
	if n := r.w.recordCalls(); n != 1 {
		t.Fatalf("record calls %d, want 1", n)
	}
}

func TestRestart_ResumesWithoutAskingAgain(t *testing.T) {
	r := newRig(t)
	id := r.record(2)
	stop := r.run(r.q)
	r.waitSent(id)
	r.w.set("w1", func(wt *workerapi.Take) { wt.Status = workerapi.StatusRunning })
	waittest.For(t, "first take running", func() bool { return r.recording(id).Takes[0].Status == store.TakeRunning })
	stop()

	// Shutdown leaves the recording as it is.
	if rec := r.recording(id); rec.Status != store.RecordingRunning {
		t.Fatalf("status after shutdown %q, want running", rec.Status)
	}
	// A download cut off by the crash is swept away by the next start.
	part := filepath.Join(r.dir, "audio", "left.123.part")
	if err := os.MkdirAll(filepath.Dir(part), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}

	r.q = r.queue()
	r.run(r.q)
	polled := r.w.pollCount("w2")
	waittest.For(t, "the new loop polling", func() bool { return r.w.pollCount("w2") > polled })
	r.w.finish("w1", "one")
	r.w.finish("w2", "two")
	rec := r.waitStatus(id, store.RecordingDone)
	if n := r.w.recordCalls(); n != 1 {
		t.Fatalf("record calls %d across the restart, want 1", n)
	}
	if rec.Takes[0].Audio == "" || rec.Takes[1].Audio == "" {
		t.Fatalf("takes after the restart %+v", rec.Takes)
	}
	if _, err := os.Stat(part); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("leftover download still there: %v", err)
	}
}

func TestRestart_SendsOnlyWhatTheWorkerNeverGot(t *testing.T) {
	r := newRig(t)
	id := r.record(3)
	// The state a crash leaves between the worker's answer and the last take being stored.
	rec, ok, err := r.st.ClaimRecording(t.Context())
	if err != nil || !ok || rec.ID != id {
		t.Fatalf("claim: %+v %v %v", rec, ok, err)
	}
	have := rec.Takes[0]
	have.WorkerRef, have.Status = "old", store.TakeRunning
	if err := r.st.UpdateTake(t.Context(), have); err != nil {
		t.Fatal(err)
	}
	r.w.takes["old"] = workerapi.Take{ID: "old", Status: workerapi.StatusRunning, Seed: 5}

	r.run(r.q)
	refs := r.waitSent(id)
	if want := []string{"old", "w1", "w2"}; !slices.Equal(refs, want) {
		t.Fatalf("worker ids %v, want %v", refs, want)
	}
	if n, asked := r.w.recordCalls(), r.w.request(0).Count; n != 1 || asked != 2 {
		t.Fatalf("record calls %d for %d takes, want 1 call for the 2 missing", n, asked)
	}
	// Named after the takes still missing, not the recording: the worker's answer to the first request, if it
	// remembers one, lists other takes.
	if got, want := r.w.request(0).Key, id+"/"+rec.Takes[1].ID; got != want {
		t.Fatalf("key %q, want %q", got, want)
	}
	for _, ref := range refs {
		r.w.finish(ref, ref)
	}
	r.waitStatus(id, store.RecordingDone)
}

func TestCancel_WhileRunning(t *testing.T) {
	r := newRig(t)
	id := r.record(2)
	r.run(r.q)
	r.waitSent(id)
	// A poll says the loop is through with asking the worker and now only follows the takes.
	waittest.For(t, "the first poll", func() bool { return r.w.pollCount("w2") >= 1 })
	before := r.n.count(r.song.ID)

	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := r.w.stopped(), []string{"w1", "w2"}; !slices.Equal(got, want) {
		t.Fatalf("stopped at the worker %v, want %v", got, want)
	}
	if rec := r.recording(id); rec.Status != store.RecordingCancelled {
		t.Fatalf("status %q, want cancelled", rec.Status)
	}
	if r.n.count(r.song.ID) <= before {
		t.Fatal("no notification for the cancel")
	}

	// The worker finishing the takes anyway changes nothing, and the loop is free for the next recording: that
	// one reaching done proves the loop saw the cancelled one and left it.
	r.w.finish("w1", "late")
	other, lyrics, style := r.newSong("Other")
	next, err := r.q.Record(t.Context(), other.ID, lyrics.ID, style.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	r.waitSent(next)
	r.w.finish("w3", "audio")
	r.waitStatus(next, store.RecordingDone)

	rec := r.recording(id)
	if rec.Status != store.RecordingCancelled {
		t.Fatalf("status %q after the loop moved on, want cancelled", rec.Status)
	}
	if got := r.currentTake(); got != "" {
		t.Fatalf("current take %q from a cancelled recording", got)
	}
	if got, want := r.w.stopped(), []string{"w1", "w2"}; !slices.Equal(got, want) {
		t.Fatalf("stopped at the worker %v, want %v and nothing twice", got, want)
	}

	// Nothing left to cancel: no error, no notification.
	before = r.n.count(r.song.ID)
	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	if r.n.count(r.song.ID) != before {
		t.Fatal("a cancel of nothing notified")
	}
}

func TestCancel_WhileTheWorkerIsAsked(t *testing.T) {
	r := newRig(t)
	r.w.gate = make(chan struct{})
	id := r.record(2)
	r.run(r.q)
	waittest.Recv(t, "the record call", r.w.entered)

	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	// The takes do not exist yet: nothing to stop so far.
	if got := r.w.stopped(); len(got) != 0 {
		t.Fatalf("stopped %v before any take was started", got)
	}
	close(r.w.gate)
	// They are stopped once the worker has answered with their ids.
	waittest.For(t, "both takes stopped", func() bool { return len(r.w.stopped()) >= 2 })
	if got, want := r.w.stopped(), []string{"w1", "w2"}; !slices.Equal(got, want) {
		t.Fatalf("stopped %v, want %v", got, want)
	}
	if rec := r.recording(id); rec.Status != store.RecordingCancelled {
		t.Fatalf("status %q, want cancelled", rec.Status)
	}
}

func TestCancel_Queued(t *testing.T) {
	r := newRig(t)
	id := r.record(2)
	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	// The loop finds nothing to do for it; a recording after it is worked on.
	next := r.record(1)
	r.run(r.q)
	r.waitSent(next)
	r.w.finish("w1", "audio")
	r.waitStatus(next, store.RecordingDone)
	if rec := r.recording(id); rec.Status != store.RecordingCancelled || rec.Takes[0].WorkerRef != "" {
		t.Fatalf("cancelled recording %+v", rec)
	}
	if got := r.w.stopped(); len(got) != 0 {
		t.Fatalf("stopped %v, want nothing: no take was ever sent", got)
	}
}

func TestCancel_WhileTheWorkerIsAway(t *testing.T) {
	r := newRig(t)
	// Never ready: the loop sits in its retry pause when the cancel comes.
	r.w.gate = make(chan struct{})
	r.w.recordErrs = []error{errors.New("away"), errors.New("away"), errors.New("away"), errors.New("away")}
	id := r.record(1)
	r.run(r.q)
	waittest.Recv(t, "the record call", r.w.entered)
	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	close(r.w.gate)

	next := r.record(1)
	waittest.For(t, "the next recording running", func() bool {
		return r.recording(next).Status == store.RecordingRunning
	})
	if rec := r.recording(id); rec.Status != store.RecordingCancelled {
		t.Fatalf("status %q, want cancelled", rec.Status)
	}
}

func TestAllTakesFailed(t *testing.T) {
	r := newRig(t)
	id := r.record(3)
	r.run(r.q)
	r.waitSent(id)
	r.w.set("w1", func(wt *workerapi.Take) { wt.Status, wt.Error = workerapi.StatusFailed, "out of memory" })
	r.w.set("w2", func(wt *workerapi.Take) { wt.Status = workerapi.StatusFailed })
	// Stopped by somebody at the Mac before anything was recorded: there is no file.
	r.w.set("w3", func(wt *workerapi.Take) { wt.Status = workerapi.StatusStopped })

	rec := r.waitStatus(id, store.RecordingFailed)
	for _, take := range rec.Takes {
		if take.Status != store.TakeFailed || take.Audio != "" || take.Error == "" {
			t.Errorf("take %+v, want failed with a reason and no audio", take)
		}
	}
	if !strings.Contains(rec.Error, "out of memory") || !strings.Contains(rec.Error, "stopped without audio") {
		t.Errorf("recording error %q, want the takes' reasons", rec.Error)
	}
	if got := r.currentTake(); got != "" {
		t.Fatalf("current take %q, want none", got)
	}
	if entries, _ := os.ReadDir(filepath.Join(r.dir, "audio")); len(entries) != 0 {
		t.Fatalf("files left by failed takes: %v", entries)
	}
}

func TestSomeTakesFail(t *testing.T) {
	r := newRig(t)
	id := r.record(4)
	r.run(r.q)
	r.waitSent(id)
	r.w.set("w1", func(wt *workerapi.Take) { wt.Status, wt.Error = workerapi.StatusFailed, "boom" })
	// The worker forgot the take.
	r.w.mu.Lock()
	delete(r.w.takes, "w2")
	// An empty file is no audio.
	r.w.audio["w3"] = nil
	r.w.takes["w3"] = workerapi.Take{ID: "w3", Status: workerapi.StatusDone}
	// Stopped with something recorded: kept.
	r.w.audio["w4"] = []byte("partial")
	r.w.takes["w4"] = workerapi.Take{ID: "w4", Status: workerapi.StatusStopped, Seconds: 30}
	r.w.mu.Unlock()

	rec := r.waitStatus(id, store.RecordingDone)
	for i, want := range []string{store.TakeFailed, store.TakeFailed, store.TakeFailed, store.TakeDone} {
		if rec.Takes[i].Status != want {
			t.Errorf("take %d: %q (%s), want %q", i, rec.Takes[i].Status, rec.Takes[i].Error, want)
		}
	}
	if got := r.currentTake(); got != rec.Takes[3].ID {
		t.Fatalf("current take %q, want the only one with audio %q", got, rec.Takes[3].ID)
	}
}

func TestAudio_RetriedUntilItArrives(t *testing.T) {
	r := newRig(t)
	// More failures than a take is given tries: a connection that breaks and a busy worker do not count.
	r.o.MaxTries = 2
	r.q = r.queue()
	id := r.record(1)
	r.run(r.q)
	r.waitSent(id)
	r.w.mu.Lock()
	r.w.audioErrs["w1"] = []error{errors.New("connection reset"), &StatusError{Code: 503}, errors.New("connection reset")}
	r.w.mu.Unlock()
	r.w.finish("w1", "whole file")

	rec := r.waitStatus(id, store.RecordingDone)
	if n := r.w.audioCount("w1"); n != 4 {
		t.Fatalf("downloads %d, want 3 broken and 1 whole", n)
	}
	got, err := os.ReadFile(filepath.Join(r.dir, filepath.FromSlash(rec.Takes[0].Audio)))
	if err != nil || string(got) != "whole file" {
		t.Fatalf("file %q, %v; want the whole one", got, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(r.dir, "audio")); len(entries) != 1 {
		t.Fatalf("files %v, want the take's alone: failed downloads leave nothing", entries)
	}
}

func TestWorkerAwayWhilePolling(t *testing.T) {
	for name, away := range map[string]error{
		"no answer": errors.New("no route to host"),
		"503":       &StatusError{Code: 503, Message: "the music service is loading"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.o.MaxTries = 2
			r.q = r.queue()
			id := r.record(1)
			r.run(r.q)
			r.waitSent(id)
			r.w.mu.Lock()
			r.w.takeErrs["w1"] = away
			r.w.mu.Unlock()
			// More polls than a failing take is given tries.
			polled := r.w.pollCount("w1")
			waittest.For(t, "polls of a sleeping Mac", func() bool { return r.w.pollCount("w1") >= polled+6 })
			if rec := r.recording(id); rec.Status != store.RecordingRunning || !open(rec.Takes[0]) {
				t.Fatalf("recording while the Mac sleeps: %+v", rec)
			}
			r.w.mu.Lock()
			delete(r.w.takeErrs, "w1")
			r.w.mu.Unlock()
			r.w.finish("w1", "audio")
			r.waitStatus(id, store.RecordingDone)
		})
	}
}

func TestTakeKeepsFailing_GivenUp(t *testing.T) {
	r := newRig(t)
	// The first take the worker starts: it answers every question about it with an error of its own.
	r.w.takeErrs["w1"] = &StatusError{Code: 500, Message: "encoder crashed"}
	id := r.record(2)
	next := r.record(1)
	r.run(r.q)
	r.waitSent(id)
	waittest.For(t, "the take given up", func() bool { return r.recording(id).Takes[0].Status == store.TakeFailed })
	take := r.recording(id).Takes[0]
	if !strings.Contains(take.Error, "given up after 5 tries") || !strings.Contains(take.Error, "encoder crashed") {
		t.Errorf("take error %q, want the tries and the worker's reason", take.Error)
	}
	if n := r.w.pollCount("w1"); n != 5 {
		t.Fatalf("polls of the failing take %d, want the 5 tries of the default", n)
	}
	// It may still be recording, and nobody follows it any more.
	if got, want := r.w.stopped(), []string{"w1"}; !slices.Equal(got, want) {
		t.Fatalf("stopped %v, want %v", got, want)
	}

	// Its sibling is not held up by it, nor is the recording behind them.
	r.w.finish("w2", "audio")
	rec := r.waitStatus(id, store.RecordingDone)
	if rec.Takes[1].Status != store.TakeDone {
		t.Fatalf("the other take %+v, want done", rec.Takes[1])
	}
	r.waitSent(next)
	r.w.finish("w3", "audio")
	r.waitStatus(next, store.RecordingDone)
	if n := r.w.pollCount("w1"); n != 5 {
		t.Fatalf("polls of the given-up take %d, want it left alone after 5", n)
	}
}

func TestTakeFailures_CountOnlyInARow(t *testing.T) {
	r := newRig(t)
	fail := &StatusError{Code: 502}
	// One short of the limit, twice, with an answer and a sleeping Mac between: never five in a row.
	r.w.takeSeq["w1"] = []error{fail, fail, fail, fail, nil, fail, fail, errors.New("no route to host"), fail, fail, nil}
	id := r.record(1)
	r.run(r.q)
	r.waitSent(id)
	waittest.For(t, "the scripted polls", func() bool { return r.w.seqLeft("w1") == 0 })
	if rec := r.recording(id); rec.Status != store.RecordingRunning || !open(rec.Takes[0]) {
		t.Fatalf("after failures that never were %d in a row: %+v", r.q.o.MaxTries, rec)
	}
	r.w.finish("w1", "audio")
	r.waitStatus(id, store.RecordingDone)
	if got := r.w.stopped(); len(got) != 0 {
		t.Fatalf("stopped %v, want nothing", got)
	}
}

func TestAudioKeepsFailing_GivenUp(t *testing.T) {
	for name, tc := range map[string]struct {
		// prepare makes the download fail; downloads is how often the worker is then asked for the file.
		prepare   func(t *testing.T, r *rig)
		downloads int
		reason    string
	}{
		"the worker fails it": {func(_ *testing.T, r *rig) {
			for range 8 {
				r.w.audioErrs["w1"] = append(r.w.audioErrs["w1"], &StatusError{Code: 500, Message: "encoder crashed"})
			}
		}, 5, "encoder crashed"},
		// A file where the takes' directory belongs: nothing can be written, as on a full disk.
		"no room here": {func(t *testing.T, r *rig) {
			if err := os.WriteFile(filepath.Join(r.dir, "audio"), []byte("in the way"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, 0, "audio"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			tc.prepare(t, r)
			id := r.record(1)
			next := r.record(1)
			r.run(r.q)
			r.waitSent(id)
			r.w.finish("w1", "whole file")

			rec := r.waitStatus(id, store.RecordingFailed)
			if !strings.Contains(rec.Error, "given up after 5 tries") || !strings.Contains(rec.Error, tc.reason) {
				t.Errorf("recording error %q, want the tries and %q", rec.Error, tc.reason)
			}
			if n := r.w.audioCount("w1"); n != tc.downloads {
				t.Fatalf("downloads %d, want %d", n, tc.downloads)
			}
			// The take is over at the worker: there is nothing to stop.
			if got := r.w.stopped(); len(got) != 0 {
				t.Fatalf("stopped %v, want nothing", got)
			}
			if parts, _ := filepath.Glob(filepath.Join(r.dir, "audio", "*")); len(parts) != 0 {
				t.Fatalf("files left by the failed downloads: %v", parts)
			}
			// The queue is free again.
			r.waitSent(next)
		})
	}
}

func TestFetchedTake_StoredThroughACancel(t *testing.T) {
	r := newRig(t)
	entered, release := make(chan struct{}, 4), make(chan struct{})
	r.through = &hookStore{Store: r.st, audioUpdate: func(context.Context, store.Take) error {
		entered <- struct{}{}
		<-release
		return nil
	}}
	r.q = r.queue()
	id := r.record(1)
	r.run(r.q)
	r.waitSent(id)
	r.w.finish("w1", "whole file")

	// The file is in place and its row about to be written when the recording is cancelled.
	waittest.Recv(t, "the fetched take being stored", entered)
	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	close(release)

	var take store.Take
	waittest.For(t, "the fetched take stored", func() bool {
		take = r.recording(id).Takes[0]
		return take.Audio != ""
	})
	got, err := os.ReadFile(filepath.Join(r.dir, filepath.FromSlash(take.Audio)))
	if err != nil || string(got) != "whole file" {
		t.Fatalf("file %q, %v; want the one its row names", got, err)
	}
	if rec := r.recording(id); rec.Status != store.RecordingCancelled {
		t.Fatalf("status %q, want cancelled", rec.Status)
	}
}

func TestFetchedTake_FileRemovedWhenNotStored(t *testing.T) {
	r := newRig(t)
	var failed sync.Once
	r.through = &hookStore{Store: r.st, audioUpdate: func(context.Context, store.Take) (err error) {
		failed.Do(func() { err = errors.New("database is locked") })
		return err
	}}
	r.q = r.queue()
	id := r.record(1)
	file := filepath.Join(r.dir, "audio", r.recording(id).Takes[0].ID+".mp3")
	// What the second download finds of the first, whose take could not be stored.
	left := make(chan error, 1)
	r.w.onAudio = func(_ string, call int) {
		if call == 2 {
			_, err := os.Stat(file)
			left <- err
		}
	}
	r.run(r.q)
	r.waitSent(id)
	r.w.finish("w1", "whole file")

	if err := waittest.Recv(t, "the second download", left); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file no row names, at the next try: %v, want it gone", err)
	}
	rec := r.waitStatus(id, store.RecordingDone)
	if got, err := os.ReadFile(file); err != nil || string(got) != "whole file" || rec.Takes[0].Audio == "" {
		t.Fatalf("file %q, %v, take %+v; want it fetched again and stored", got, err, rec.Takes[0])
	}
	if n := r.w.audioCount("w1"); n != 2 {
		t.Fatalf("downloads %d, want 2", n)
	}
}

func TestSongDeletedWhileRecording(t *testing.T) {
	r := newRig(t)
	id := r.record(1)
	r.run(r.q)
	r.waitSent(id)
	// Deleted without a cancel: nobody stopped the take at the worker.
	if err := r.st.DeleteSong(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	waittest.For(t, "the orphaned take stopped", func() bool { return len(r.w.stopped()) >= 1 })
	if got, want := r.w.stopped(), []string{"w1"}; !slices.Equal(got, want) {
		t.Fatalf("stopped %v, want %v", got, want)
	}
	// The loop drops what is gone and takes the next recording.
	other, lyrics, style := r.newSong("Other")
	next, err := r.q.Record(t.Context(), other.ID, lyrics.ID, style.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	r.waitSent(next)
	r.w.finish("w2", "audio")
	r.waitStatus(next, store.RecordingDone)
}

func TestRun_OldestFirstOneAtATime(t *testing.T) {
	r := newRig(t)
	first := r.record(1)
	second := r.record(1)
	r.run(r.q)
	r.waitSent(first)
	// The first take is polled, so the loop had its chance to start the second recording, and did not.
	polled := r.w.pollCount("w1")
	waittest.For(t, "polls of the first", func() bool { return r.w.pollCount("w1") >= polled+3 })
	if rec := r.recording(second); rec.Status != store.RecordingQueued {
		t.Fatalf("second recording %q while the first runs, want queued", rec.Status)
	}
	if st := r.q.Status(t.Context()); st.Waiting != 2 {
		t.Fatalf("waiting %d, want 2", st.Waiting)
	}
	r.w.finish("w1", "one")
	r.waitStatus(first, store.RecordingDone)
	r.waitSent(second)
	r.w.finish("w2", "two")
	r.waitStatus(second, store.RecordingDone)
	if n := r.w.recordCalls(); n != 2 {
		t.Fatalf("record calls %d, want 2", n)
	}
}

func TestStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		info workerapi.Info
		err  error
		want api.Status
	}{
		"ready":   {workerapi.Info{Ready: true, Model: "flash"}, nil, api.Status{Worker: api.WorkerReady, Model: "flash"}},
		"busy":    {workerapi.Info{Ready: true, Busy: true, Model: "yue2"}, nil, api.Status{Worker: api.WorkerBusy, Model: "yue2"}},
		"loading": {workerapi.Info{Busy: true}, nil, api.Status{Worker: api.WorkerLoading}},
		"tunes":   {workerapi.Info{Ready: true, Tunes: true}, nil, api.Status{Worker: api.WorkerReady, Tunes: true}},
		"503":     {workerapi.Info{}, &StatusError{Code: 503}, api.Status{Worker: api.WorkerLoading}},
		"away":    {workerapi.Info{Model: "stale"}, errors.New("no route to host"), api.Status{Worker: api.WorkerAway}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.w.info, r.w.infoErr = tc.info, tc.err
			if got := r.q.Status(t.Context()); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestStatus_CachedBriefly(t *testing.T) {
	r := newRig(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.q.now = func() time.Time { return now }

	if got := r.q.Status(t.Context()); got.Worker != api.WorkerReady {
		t.Fatalf("status %+v", got)
	}
	r.w.mu.Lock()
	r.w.info.Busy = true
	r.w.mu.Unlock()
	r.record(1)
	// Within the window the worker is not asked again; what waits is always fresh.
	if got := r.q.Status(t.Context()); got.Worker != api.WorkerReady || got.Waiting != 1 {
		t.Fatalf("status %+v, want the cached ready and 1 waiting", got)
	}
	if r.w.infoCalls != 1 {
		t.Fatalf("info calls %d, want 1", r.w.infoCalls)
	}
	now = now.Add(r.q.o.StatusTTL)
	if got := r.q.Status(t.Context()); got.Worker != api.WorkerBusy {
		t.Fatalf("status %+v after the window, want busy", got)
	}
	if r.w.infoCalls != 2 {
		t.Fatalf("info calls %d, want 2", r.w.infoCalls)
	}

	// A caller that left does not leave its "away" behind for the next one.
	now = now.Add(r.q.o.StatusTTL)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	r.w.infoErr = context.Canceled
	if got := r.q.Status(gone); got.Worker != api.WorkerAway {
		t.Fatalf("status %+v for a cancelled caller", got)
	}
	r.w.infoErr = nil
	if got := r.q.Status(t.Context()); got.Worker != api.WorkerBusy {
		t.Fatalf("status %+v, want the worker asked again", got)
	}
}

func TestRun_ReturnsWhenIdle(t *testing.T) {
	r := newRig(t)
	stop := r.run(r.q)
	stop() // fails the test as hung if Run does not return
}

func TestOptionsDefaults(t *testing.T) {
	o := Options{RetryMin: time.Minute}.withDefaults()
	if o.PollInterval != 2*time.Second || o.StatusTTL != 3*time.Second || o.AudioTimeout != 10*time.Minute {
		t.Fatalf("defaults %+v", o)
	}
	if o.RetryMax != time.Minute {
		t.Fatalf("RetryMax %v below RetryMin, want it raised to %v", o.RetryMax, o.RetryMin)
	}
	b := backoff{min: time.Second, max: 5 * time.Second}
	var got []time.Duration
	for range 4 {
		got = append(got, b.next())
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second}; !slices.Equal(got, want) {
		t.Fatalf("pauses %v, want %v", got, want)
	}
	b.reset()
	if d := b.next(); d != time.Second {
		t.Fatalf("pause after a reset %v, want %v", d, time.Second)
	}
}
