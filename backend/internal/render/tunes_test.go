package render

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

var (
	_ TuneStore  = (*store.Store)(nil)
	_ TuneWorker = (*Client)(nil)
)

type tuneCall struct {
	body, mime string
	size       int64
}

type tuneReply struct {
	tune workerapi.Tune
	err  error
}

// ear is a worker that listens as the test says: each call reads the file, tells entered and waits for one of
// replies, or for its caller to give up.
type ear struct {
	mu      sync.Mutex
	calls   []tuneCall
	entered chan struct{}
	replies chan tuneReply
}

func (e *ear) Tune(ctx context.Context, audio io.Reader, size int64, mime string) (workerapi.Tune, error) {
	raw, err := io.ReadAll(audio)
	if err != nil {
		return workerapi.Tune{}, err
	}
	e.mu.Lock()
	e.calls = append(e.calls, tuneCall{string(raw), mime, size})
	e.mu.Unlock()
	e.entered <- struct{}{}
	select {
	case r := <-e.replies:
		return r.tune, r.err
	case <-ctx.Done():
		return workerapi.Tune{}, ctx.Err()
	}
}

func (e *ear) heard() []tuneCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.calls)
}

var melody = tuneReply{tune: workerapi.Tune{Score: "X:1", BPM: 121, Keyscale: "D minor", Beats: 4, Seconds: 200.2}}

type tuneRig struct {
	*rig
	ear *ear
	lo  ListenerOptions
	l   *Listener
}

func newTuneRig(t *testing.T) *tuneRig {
	t.Helper()
	r := &tuneRig{rig: newRig(t), ear: &ear{entered: make(chan struct{}, 64), replies: make(chan tuneReply, 64)},
		lo: ListenerOptions{RetryMin: time.Millisecond, RetryMax: 2 * time.Millisecond}}
	r.l = r.listener()
	return r
}

func (r *tuneRig) listener() *Listener {
	return NewListener(r.st, r.ear, r.n, r.q.Wake, r.dir, slog.New(slog.DiscardHandler), r.lo)
}

// listen starts l's loop and returns what stops it and waits for its return.
func (r *tuneRig) listen(l *Listener) (stop func()) {
	r.t.Helper()
	ctx, cancel := context.WithCancel(r.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := l.Run(ctx); err != nil {
			r.t.Errorf("Run: %v", err)
		}
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		waittest.Done(r.t, "the listener returning", done)
	})
	r.t.Cleanup(stop)
	return stop
}

func (r *tuneRig) drop(content string) string {
	r.t.Helper()
	id, err := r.l.Listen(r.t.Context(), r.song.ID, "Autobahn.mp3", strings.NewReader(content), "audio/mpeg")
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *tuneRig) tune(id string) store.Tune {
	r.t.Helper()
	tune, err := r.st.Tune(r.t.Context(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return tune
}

func (r *tuneRig) waitTune(id, status string) store.Tune {
	r.t.Helper()
	waittest.For(r.t, "tune "+status, func() bool { return r.tune(id).Status == status })
	return r.tune(id)
}

// files are the dropped recordings still kept.
func (r *tuneRig) files() []string {
	entries, _ := os.ReadDir(filepath.Join(r.dir, tuneDir))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func (r *tuneRig) noFiles() {
	r.t.Helper()
	waittest.For(r.t, "the dropped files removed", func() bool { return len(r.files()) == 0 })
}

func (r *tuneRig) items() []store.Item {
	r.t.Helper()
	th, err := r.st.Thread(r.t.Context(), r.song.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return th.Items
}

func TestListen_ToRecording(t *testing.T) {
	r := newTuneRig(t)
	id := r.drop("the bytes")
	if got := r.tune(id); got.Status != store.TuneListening || got.Name != "Autobahn.mp3" || got.File != api.TuneName(id, "mp3") {
		t.Fatalf("dropped tune %+v", got)
	}
	if got := r.items(); len(got) != 1 || got[0].Kind != store.ItemTune || got[0].Ref != id {
		t.Fatalf("thread items %+v, want the tune's card", got)
	}
	if r.n.count(r.song.ID) != 1 {
		t.Fatalf("notifications %d, want 1", r.n.count(r.song.ID))
	}

	// A recording asked for now waits, and one of another song goes first.
	bare, err := r.st.AddStyle(t.Context(), store.Style{SongID: r.song.ID, Summary: "warm"})
	if err != nil {
		t.Fatal(err)
	}
	r.style = bare
	waits := r.record(1)
	other, lyrics, style := r.newSong("Other")
	free, err := r.q.Record(t.Context(), other.ID, lyrics.ID, style.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	r.run(r.q)
	r.waitSent(free)
	r.w.finish("w1", "audio")
	r.waitStatus(free, store.RecordingDone)
	if got := r.recording(waits); got.Status != store.RecordingQueued || got.TuneID != id {
		t.Fatalf("the recording that waits for the tune: %+v", got)
	}

	// While the loop is idle: it is the end of the listening that wakes it.
	r.listen(r.l)
	r.ear.replies <- melody
	got := r.waitTune(id, store.TuneReady)
	if got.Score != "X:1" || got.BPM != 121 || got.Keyscale != "D minor" || got.Beats != 4 || got.Seconds != 200.2 || got.File != "" {
		t.Errorf("tune heard %+v", got)
	}
	if calls := r.ear.heard(); len(calls) != 1 || calls[0] != (tuneCall{"the bytes", "audio/mpeg", 9}) {
		t.Errorf("the worker was sent %+v", calls)
	}
	r.noFiles()
	r.waitSent(waits)
	req := r.w.request(1)
	if req.Score != "X:1" || req.Octaves != 0 || req.Seconds != 201 {
		t.Errorf("recorded with %+v, want the tune's score and length", req)
	}
	r.w.finish("w2", "audio")
	r.waitStatus(waits, store.RecordingDone)

	// Moved, the next one is sung higher; it is as long as the tune, whatever length the style names.
	if err := r.st.SetTuneOctaves(t.Context(), r.song.ID, id, 1); err != nil {
		t.Fatal(err)
	}
	long, err := r.st.AddStyle(t.Context(), store.Style{SongID: r.song.ID, Summary: "warm", Seconds: 90})
	if err != nil {
		t.Fatal(err)
	}
	r.style = long
	next := r.record(1)
	r.waitSent(next)
	if req := r.w.request(2); req.Score != "X:1" || req.Octaves != 1 || req.Seconds != 201 {
		t.Errorf("recorded with %+v, want the tune's length", req)
	}
	if got := r.recording(next); got.TuneOctaves != 1 {
		t.Errorf("octaves kept with the recording: %d, want 1", got.TuneOctaves)
	}
}

func TestListen_Refused(t *testing.T) {
	r := newTuneRig(t)
	broken := errors.New("broken off")
	for name, tc := range map[string]struct {
		song, file, mime string
		body             io.Reader
		want             error
	}{
		"no audio":     {r.song.ID, "notes.txt", "text/plain", strings.NewReader("x"), api.ErrNotAudio},
		"no type":      {r.song.ID, "notes", "", strings.NewReader("x"), api.ErrNotAudio},
		"empty":        {r.song.ID, "a.mp3", "audio/mpeg", strings.NewReader(""), api.ErrNotAudio},
		"broken off":   {r.song.ID, "a.mp3", "audio/mpeg", io.MultiReader(strings.NewReader("half"), errReader{broken}), broken},
		"unknown song": {"nope", "a.mp3", "audio/mpeg", strings.NewReader("x"), store.ErrNotFound},
	} {
		if _, err := r.l.Listen(t.Context(), tc.song, tc.file, tc.body, tc.mime); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if got := r.files(); len(got) != 0 {
			t.Errorf("%s: files left %v", name, got)
		}
	}
	if got := r.items(); len(got) != 0 {
		t.Errorf("refused files left cards: %+v", got)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func TestTuneExt(t *testing.T) {
	for _, tc := range []struct {
		name, mime, ext, sent string
	}{
		{"a.MP3", "", "mp3", "audio/mpeg"},
		{"a.flac", "application/octet-stream", "flac", "audio/flac"},
		{"noname", "audio/x-m4a; codecs=x", "m4a", "audio/mp4"},
		{"a.weird", "audio/midi", anyAudio, "application/octet-stream"},
		// The extension is ours, never the name's.
		{"a./../x", "audio/wav", "wav", "audio/wav"},
	} {
		ext, ok := tuneExt(tc.name, tc.mime)
		if !ok || ext != tc.ext || tuneType("tunes/x."+ext) != tc.sent {
			t.Errorf("%s (%s): %q %v, sent as %q", tc.name, tc.mime, ext, ok, tuneType("tunes/x."+ext))
		}
	}
}

func TestListen_WorkerNotReady_AskedAgain(t *testing.T) {
	r := newTuneRig(t)
	r.lo.MaxTries = 2
	r.l = r.listener()
	away := errors.New("no route to host")
	// More often than a failing worker is asked; one failure between counts alone.
	for _, err := range []error{&StatusError{Code: 503}, away, &StatusError{Code: 502}, &StatusError{Code: 503}, away} {
		r.ear.replies <- tuneReply{err: err}
	}
	r.ear.replies <- melody
	id := r.drop("the bytes")
	r.listen(r.l)
	r.waitTune(id, store.TuneReady)
	calls := r.ear.heard()
	if len(calls) != 6 || calls[5].body != "the bytes" {
		t.Fatalf("%d calls, the last with %q; want the whole file 6 times", len(calls), calls[len(calls)-1].body)
	}
}

func TestListen_Fails(t *testing.T) {
	for name, tc := range map[string]struct {
		replies []tuneReply
		note    string
	}{
		"cannot listen": {[]tuneReply{{err: &StatusError{Code: 501}}}, noteNoTunes},
		"too large":     {[]tuneReply{{err: &StatusError{Code: 413}}}, noteTooLarge},
		"no melody":     {[]tuneReply{{err: &StatusError{Code: 422}}}, noteNoTune},
		"no score":      {[]tuneReply{{tune: workerapi.Tune{Seconds: 3}}}, noteNoTune},
		"refused":       {[]tuneReply{{err: &StatusError{Code: 404}}}, noteTuneError},
		"keeps failing": {[]tuneReply{{err: &StatusError{Code: 400}}, {err: &StatusError{Code: 502}}, {err: &StatusError{Code: 500}}},
			noteTuneError},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTuneRig(t)
			r.lo.MaxTries = 3
			r.l = r.listener()
			for _, reply := range tc.replies {
				r.ear.replies <- reply
			}
			id := r.drop("the bytes")
			waits := r.record(1)
			r.run(r.q)
			r.listen(r.l)
			if got := r.waitTune(id, store.TuneFailed); got.Error == "" || got.File != "" {
				t.Errorf("failed tune %+v", got)
			}
			// The recording goes on without it.
			r.waitSent(waits)
			if got := r.recording(waits); got.TuneID != "" || r.w.request(0).Score != "" {
				t.Errorf("recording %+v asked with %+v, want no tune", got, r.w.request(0))
			}
			r.noFiles()
			items := r.items()
			if last := items[len(items)-1]; last.Kind != store.ItemNote || last.Text != tc.note {
				t.Errorf("last item %+v, want the note %q", last, tc.note)
			}
			if n := len(r.ear.heard()); n != len(tc.replies) {
				t.Errorf("%d calls, want %d", n, len(tc.replies))
			}
		})
	}
}

func TestListen_FileGone(t *testing.T) {
	r := newTuneRig(t)
	id := r.drop("the bytes")
	if err := os.Remove(filepath.Join(r.dir, filepath.FromSlash(r.tune(id).File))); err != nil {
		t.Fatal(err)
	}
	r.listen(r.l)
	r.waitTune(id, store.TuneFailed)
	if n := len(r.ear.heard()); n != 0 {
		t.Errorf("%d calls without a file", n)
	}
}

func TestCancelTune_WhileListening(t *testing.T) {
	r := newTuneRig(t)
	id := r.drop("one")
	second := r.drop("two")
	waits := r.record(1)
	r.run(r.q)
	r.listen(r.l)
	waittest.Recv(t, "the worker being asked", r.ear.entered)
	if err := r.l.Cancel(t.Context(), r.song.ID, ""); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{id, second} {
		if got := r.tune(id); got.Status != store.TuneCancelled {
			t.Errorf("tune %+v, want cancelled", got)
		}
	}
	r.noFiles()
	r.waitSent(waits)
	if got := r.recording(waits).TuneID; got != "" {
		t.Errorf("the recording still names tune %q", got)
	}

	// The loop is free at once: the call to the worker was given up.
	third := r.drop("three")
	waittest.Recv(t, "the worker being asked again", r.ear.entered)
	r.ear.replies <- melody
	r.waitTune(third, store.TuneReady)
	for _, it := range r.items() {
		if it.Kind == store.ItemNote {
			t.Errorf("a cancel left a note: %+v", it)
		}
	}
	// Nothing left to cancel: no error, no notification.
	before := r.n.count(r.song.ID)
	if err := r.l.Cancel(t.Context(), r.song.ID, ""); err != nil || r.n.count(r.song.ID) != before {
		t.Errorf("cancel of nothing: %v, %d notifications", err, r.n.count(r.song.ID)-before)
	}
}

// Named, only that tune is stopped: neither the other ones nor a file still expected.
func TestCancelTune_One(t *testing.T) {
	r := newTuneRig(t)
	first, second, third := r.drop("one"), r.drop("two"), r.drop("three")
	r.l.Expect(r.song.ID)
	r.listen(r.l)
	waittest.Recv(t, "the worker being asked", r.ear.entered)
	cancel := func(id string) {
		t.Helper()
		if err := r.l.Cancel(t.Context(), r.song.ID, id); err != nil {
			t.Fatal(err)
		}
	}

	// One that waits its turn: the one being listened to goes on.
	cancel(second)
	if got := []string{r.tune(first).Status, r.tune(second).Status, r.tune(third).Status}; !slices.Equal(got,
		[]string{store.TuneListening, store.TuneCancelled, store.TuneListening}) {
		t.Fatalf("statuses %v, want only the second cancelled", got)
	}
	if n := len(r.files()); n != 2 {
		t.Errorf("%d files kept, want those of the other two", n)
	}
	if !r.l.Expected(r.song.ID) {
		t.Error("the expected file is given up on")
	}
	r.ear.replies <- melody
	r.waitTune(first, store.TuneReady)

	// The one being listened to: the call to the worker is given up, and the loop is free.
	waittest.Recv(t, "the worker being asked for the third", r.ear.entered)
	cancel(third)
	fourth := r.drop("four")
	// Answered only once asked: the call given up could take the answer otherwise.
	waittest.Recv(t, "the worker being asked for the fourth", r.ear.entered)
	r.ear.replies <- melody
	r.waitTune(fourth, store.TuneReady)
	if calls := r.ear.heard(); len(calls) != 3 || calls[1].body != "three" || calls[2].body != "four" {
		t.Errorf("the worker was sent %+v", calls)
	}
}

func TestListen_Restart(t *testing.T) {
	r := newTuneRig(t)
	id := r.drop("the bytes")
	stop := r.listen(r.l)
	waittest.Recv(t, "the worker being asked", r.ear.entered)
	stop()
	kept := filepath.Base(r.tune(id).File)
	if got := r.tune(id); got.Status != store.TuneListening || !slices.Equal(r.files(), []string{kept}) {
		t.Fatalf("after the shutdown %+v, files %v", got, r.files())
	}
	// What a crash leaves: a file half-written, and one whose row was never stored.
	for _, name := range []string{"x.mp3.123.part", "y.mp3"} {
		if err := os.WriteFile(filepath.Join(r.dir, tuneDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.l = r.listener()
	r.listen(r.l)
	waittest.Recv(t, "the worker being asked again", r.ear.entered)
	if got := r.files(); !slices.Equal(got, []string{kept}) {
		t.Errorf("files after the start %v, want %v", got, kept)
	}
	r.ear.replies <- melody
	r.waitTune(id, store.TuneReady)
	r.noFiles()
}

// A file on its way when the loop starts is not taken for a leftover.
func TestListen_SweepSparesAnUpload(t *testing.T) {
	r := newTuneRig(t)
	body, sender := io.Pipe()
	type result struct {
		id  string
		err error
	}
	done := make(chan result, 1)
	go func() {
		id, err := r.l.Listen(r.t.Context(), r.song.ID, "a.mp3", body, "audio/mpeg")
		done <- result{id, err}
	}()
	if _, err := sender.Write([]byte("first ")); err != nil {
		t.Fatal(err)
	}
	// A leftover beside it shows that the sweep has been.
	if err := os.WriteFile(filepath.Join(r.dir, tuneDir, "old.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.listen(r.l)
	waittest.For(t, "the sweep", func() bool { return len(r.files()) == 1 })
	if _, err := sender.Write([]byte("second")); err != nil {
		t.Fatal(err)
	}
	_ = sender.Close()
	res := waittest.Recv(t, "the file taken", done)
	if res.err != nil {
		t.Fatal(res.err)
	}
	r.ear.replies <- melody
	r.waitTune(res.id, store.TuneReady)
	if got := r.ear.heard()[0].body; got != "first second" {
		t.Errorf("the worker was sent %q", got)
	}
}

func TestExpect(t *testing.T) {
	r := newTuneRig(t)
	ctx := waittest.Context(t)
	if err := r.l.Await(ctx, r.song.ID); err != nil || r.l.Expected(r.song.ID) {
		t.Fatalf("waiting for a file nobody expects: %v", err)
	}

	// Taken: the tune is there by the time the wait is over.
	r.l.Expect(r.song.ID)
	if !r.l.Expected(r.song.ID) || r.l.Expected("another") {
		t.Fatal("the file is not expected, or for every song")
	}
	left, cancel := context.WithCancel(ctx)
	cancel()
	if err := r.l.Await(left, r.song.ID); !errors.Is(err, context.Canceled) {
		t.Errorf("a waiter that left: %v", err)
	}
	stored := make(chan int, 1)
	go func() {
		_ = r.l.Await(ctx, r.song.ID)
		tunes, _ := r.st.ListeningTunes(ctx)
		stored <- len(tunes)
	}()
	r.drop("the bytes")
	if n := waittest.Recv(t, "the wait ending", stored); n != 1 {
		t.Errorf("%d tunes when the wait ended, want 1", n)
	}

	// Refused: nothing to wait for either.
	r.l.Expect(r.song.ID)
	if _, err := r.l.Listen(ctx, r.song.ID, "a.txt", strings.NewReader("x"), ""); !errors.Is(err, api.ErrNotAudio) {
		t.Fatal(err)
	}
	if r.l.Expected(r.song.ID) {
		t.Error("a refused file is still expected")
	}
}

// "Go on without it" while the file is still arriving: the wait ends at once and the file is not taken.
func TestExpect_CancelledWhileArriving(t *testing.T) {
	r := newTuneRig(t)
	r.l.Expect(r.song.ID)
	body, sender := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := r.l.Listen(r.t.Context(), r.song.ID, "a.mp3", body, "audio/mpeg")
		done <- err
	}()
	if _, err := sender.Write([]byte("half")); err != nil {
		t.Fatal(err)
	}
	if err := r.l.Cancel(t.Context(), r.song.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := r.l.Await(waittest.Context(t), r.song.ID); err != nil {
		t.Fatal(err)
	}
	_ = sender.Close()
	if err := waittest.Recv(t, "the upload ending", done); !errors.Is(err, api.ErrDropCancelled) {
		t.Errorf("the late file: %v, want %v", err, api.ErrDropCancelled)
	}
	if got := r.files(); len(got) != 0 || len(r.items()) != 0 {
		t.Errorf("the late file left %v and %d cards", got, len(r.items()))
	}
}

func TestExpect_NeverArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewListener(nil, nil, nil, nil, "", slog.New(slog.DiscardHandler), ListenerOptions{})
		l.Expect("s")
		began := time.Now()
		if err := l.Await(t.Context(), "s"); err != nil {
			t.Fatal(err)
		}
		if got := time.Since(began); got != time.Minute {
			t.Errorf("waited %v for a file that never came, want a minute", got)
		}
		if l.Expected("s") {
			t.Error("still expected")
		}

		// Once it arrives the limit no longer counts: the upload may take longer.
		l.Expect("s")
		e := l.arriving("s")
		time.Sleep(2 * time.Minute)
		if !l.Expected("s") {
			t.Error("given up on during its upload")
		}
		l.settle("s", e)
	})
}

func TestClient_Tune(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != workerapi.PathTunes {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"busy"}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if string(raw) != "the bytes" || r.ContentLength != 9 || r.Header.Get("Content-Type") != "audio/flac" {
			t.Errorf("got %q, %d bytes of %q", raw, r.ContentLength, r.Header.Get("Content-Type"))
		}
		_, _ = io.WriteString(w, `{"score":"X:1","seconds":12.5}`)
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := waittest.Context(t)
	got, err := c.Tune(ctx, strings.NewReader("the bytes"), 9, "audio/flac")
	if err != nil || got.Score != "X:1" || got.Seconds != 12.5 {
		t.Fatalf("%+v, %v", got, err)
	}
	status = http.StatusServiceUnavailable
	_, err = c.Tune(ctx, strings.NewReader("the bytes"), 9, "audio/flac")
	var se *StatusError
	if !errors.As(err, &se) || se.Code != status || !away(err) {
		t.Fatalf("a busy worker: %v", err)
	}
}
