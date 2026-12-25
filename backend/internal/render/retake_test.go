package render

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// done records count takes to their end and returns the finished recording.
func (r *rig) done(count int) store.Recording {
	r.t.Helper()
	id := r.record(count)
	for _, ref := range r.waitSent(id) {
		r.w.finish(ref, "audio of "+ref)
	}
	return r.waitStatus(id, store.RecordingDone)
}

func (r *rig) take(id string) store.Take {
	r.t.Helper()
	t, err := r.st.Take(r.t.Context(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return t
}

func TestRetake_ToDone(t *testing.T) {
	r := newRig(t)
	r.run(r.q)
	src := r.done(1).Takes[0]
	// A Mac that is not ready is waited for, as for a recording from scratch.
	r.w.retakeErrs = []error{&StatusError{Code: 503}, errors.New("dial tcp: connect: no route to host")}

	// More than one is not to be had: the music service refuses a second retake while the first renders.
	id, err := r.q.Retake(t.Context(), r.song.ID, src.ID, 42.5, 3)
	if err != nil {
		t.Fatal(err)
	}
	th, err := r.st.Thread(t.Context(), r.song.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := th.Items[len(th.Items)-1]; len(th.Items) != 2 || last.Kind != store.ItemRecording || last.Ref != id {
		t.Fatalf("thread items %+v, want a second recording card for %s", th.Items, id)
	}
	rec := r.recording(id)
	if rec.SourceTakeID != src.ID || rec.KeepSeconds != 42.5 || rec.LyricsID != r.lyrics.ID || rec.StyleID != r.style.ID ||
		len(rec.Takes) != 1 {
		t.Fatalf("queued retake %+v, want one take from take %s at 42.5 with the take's versions", rec, src.ID)
	}

	if refs := r.waitSent(id); len(refs) != 1 || refs[0] != "w2" {
		t.Fatalf("worker ids %v, want w2", refs)
	}
	want := retakeCall{ref: "w1", req: workerapi.RetakeRequest{Seconds: 42.5, Count: 1, Key: id + "/" + rec.Takes[0].ID}}
	if n := r.w.retakeCalls(); n != 3 {
		t.Fatalf("retake calls %d, want 2 not taken and 1 taken", n)
	}
	for i := range 3 {
		if got := r.w.retake(i); got != want {
			t.Fatalf("retake call %d: %+v, want %+v", i, got, want)
		}
	}
	if n := r.w.recordCalls(); n != 1 {
		t.Fatalf("record calls %d, want only the first recording's", n)
	}

	// From here on it is a recording like any other.
	r.w.finish("w2", "second")
	rec = r.waitStatus(id, store.RecordingDone)
	if take := rec.Takes[0]; take.Status != store.TakeDone || !take.HasAudio || take.Seed != 1002 {
		t.Fatalf("take of the retake: %+v", take)
	}
	if got := r.currentTake(); got != src.ID {
		t.Fatalf("current take %q, want it kept at %q", got, src.ID)
	}

	// A take of a retake records on from the same versions; no count is one take too.
	again, err := r.q.Retake(t.Context(), r.song.ID, rec.Takes[0].ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	r.waitSent(again)
	if got := r.recording(again); got.LyricsID != r.lyrics.ID || got.StyleID != r.style.ID ||
		got.SourceTakeID != rec.Takes[0].ID || len(got.Takes) != 1 {
		t.Fatalf("retake of a retake %+v", got)
	}
	if got := r.w.retake(3); got.ref != "w2" || got.req.Seconds != 10 || got.req.Count != 1 {
		t.Fatalf("second retake asked %+v, want take w2 from 10 s", got)
	}
}

func TestRetake_Validation(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	r.run(r.q)
	src := r.done(1).Takes[0] // 180 s long
	other, _, _ := r.newSong("Other")
	// A second recording that is still on its way: its take has the worker's id and no audio.
	second := r.record(1)
	r.waitSent(second)
	running := r.recording(second).Takes[0]
	before, _ := r.st.OpenRecordings(ctx)

	for name, tc := range map[string]struct {
		song, take string
		seconds    float64
		want       error
	}{
		"unknown take":       {r.song.ID, "nope", 10, ErrNoTake},
		"another song":       {other.ID, src.ID, 10, ErrNoTake},
		"unknown song":       {"nope", src.ID, 10, ErrNoTake},
		"not finished":       {r.song.ID, running.ID, 10, ErrNoTake},
		"at the start":       {r.song.ID, src.ID, 0, ErrOutside},
		"before the start":   {r.song.ID, src.ID, -3, ErrOutside},
		"at the end":         {r.song.ID, src.ID, 180, ErrOutside},
		"past the end":       {r.song.ID, src.ID, 200, ErrOutside},
		"not a number":       {r.song.ID, src.ID, math.NaN(), ErrOutside},
		"outside, not yours": {other.ID, src.ID, 500, ErrNoTake},
	} {
		if _, err := r.q.Retake(ctx, tc.song, tc.take, tc.seconds, 1); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if n, _ := r.st.OpenRecordings(ctx); n != before {
		t.Fatalf("%d recordings open after refused requests, want %d as before", n, before)
	}

	// A failed take has nothing to keep.
	r.w.set("w2", func(wt *workerapi.Take) { wt.Status, wt.Error = workerapi.StatusFailed, "out of memory" })
	r.waitStatus(second, store.RecordingFailed)
	if _, err := r.q.Retake(ctx, r.song.ID, running.ID, 10, 1); !errors.Is(err, ErrNoTake) {
		t.Fatalf("retake of a failed take: %v, want %v", err, ErrNoTake)
	}

	// Just inside the take is inside.
	if _, err := r.q.Retake(ctx, r.song.ID, src.ID, 179.5, 1); err != nil {
		t.Fatal(err)
	}
}

func TestRetake_OnlyTheFlashModel(t *testing.T) {
	for name, tc := range map[string]struct {
		model   string
		infoErr error
		want    error
	}{
		"flash":         {"flash", nil, nil},
		"spelt its way": {"ACE Flash v2", nil, nil},
		"another model": {"yue2", nil, ErrNoRetake},
		// Nobody to ask: queued, and refused by the worker later if it must be.
		"worker away":    {"yue2", errors.New("no route to host"), nil},
		"worker loading": {"", nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			stop := r.run(r.q)
			src := r.done(1).Takes[0]
			stop()
			r.w.info.Model, r.w.infoErr = tc.model, tc.infoErr
			asked := r.w.infoCalls

			id, err := r.q.Retake(t.Context(), r.song.ID, src.ID, 30, 1)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Retake: %v, want %v", err, tc.want)
			}
			if r.w.infoCalls != asked+1 {
				t.Fatalf("info calls %d, want the worker asked once for its model", r.w.infoCalls-asked)
			}
			n, _ := r.st.OpenRecordings(t.Context())
			if tc.want != nil && (id != "" || n != 0) {
				t.Fatalf("refused retake left recording %q, %d open", id, n)
			}
			if tc.want == nil && n != 1 {
				t.Fatalf("%d recordings open, want the retake queued", n)
			}
		})
	}
}

func TestRetake_TheModelThatRecordedTheTake(t *testing.T) {
	for name, tc := range map[string]struct {
		// recorded is the model loaded while the take was recorded, empty for a worker that did not say; loaded
		// the one loaded when the retake is asked for.
		recorded, loaded string
		want             error
		// asked is how often the worker is asked for its model by the retake.
		asked int
	}{
		"recorded by flash, flash loaded":       {"ACE FLASH v2", "flash", nil, 1},
		"recorded by another, flash loaded":     {"yue2", "flash", ErrNoRetake, 0},
		"recorded by another, worker away":      {"yue2", "", ErrNoRetake, 0},
		"recorded by flash, another loaded":     {"flash", "yue2", ErrNoRetake, 1},
		"recorded by nobody known, flash":       {"", "Flash", nil, 1},
		"recorded by nobody known, another":     {"", "yue2", ErrNoRetake, 1},
		"recorded by nobody known, worker away": {"", "", nil, 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.w.info.Model = tc.recorded
			if tc.recorded == "" {
				r.w.infoErr = errors.New("no route to host")
			}
			stop := r.run(r.q)
			src := r.done(1)
			stop()
			if src.Model != tc.recorded {
				t.Fatalf("recording stored model %q, want %q", src.Model, tc.recorded)
			}
			r.w.info.Model, r.w.infoErr = tc.loaded, nil
			if tc.loaded == "" {
				r.w.infoErr = errors.New("no route to host")
			}
			asked := r.w.infoCalls

			id, err := r.q.Retake(t.Context(), r.song.ID, src.Takes[0].ID, 30, 1)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Retake: %v, want %v", err, tc.want)
			}
			if got := r.w.infoCalls - asked; got != tc.asked {
				t.Fatalf("the worker asked %d times for its model, want %d", got, tc.asked)
			}
			n, _ := r.st.OpenRecordings(t.Context())
			if tc.want != nil && (id != "" || n != 0) {
				t.Fatalf("refused retake left recording %q, %d open", id, n)
			}
			if tc.want == nil && n != 1 {
				t.Fatalf("%d recordings open, want the retake queued", n)
			}
		})
	}
}

func TestRetake_StoresItsOwnModel(t *testing.T) {
	r := newRig(t)
	r.run(r.q)
	src := r.done(1)
	if src.Model != "flash" {
		t.Fatalf("recording stored model %q, want flash", src.Model)
	}
	// The retake is recorded by what is loaded then, and its take is recorded on from by that.
	r.w.setInfo(func(i *workerapi.Info) { i.Model = "Flash 2" })
	id, err := r.q.Retake(t.Context(), r.song.ID, src.Takes[0].ID, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	r.waitSent(id)
	r.w.finish("w2", "second")
	if rec := r.waitStatus(id, store.RecordingDone); rec.Model != "Flash 2" {
		t.Fatalf("retake stored model %q, want the one loaded when it was recorded", rec.Model)
	}
	if got := r.recording(src.ID).Model; got != "flash" {
		t.Fatalf("the source recording's model is %q now, want it kept", got)
	}
}

// goneStore is the real store that loses a take on request.
type goneStore struct {
	*store.Store
	gone atomic.Pointer[string]
}

func (g *goneStore) Take(ctx context.Context, id string) (store.Take, error) {
	if gone := g.gone.Load(); gone != nil && *gone == id {
		return store.Take{}, store.ErrNotFound
	}
	return g.Store.Take(ctx, id)
}

func TestRetake_SourceGone_Fails(t *testing.T) {
	r := newRig(t)
	gs := &goneStore{Store: r.st}
	r.through = gs
	r.q = r.queue()
	stop := r.run(r.q)
	src := r.done(1).Takes[0]
	stop()

	// Queued while nothing runs; the take vanishes before the recording has its turn.
	id, err := r.q.Retake(t.Context(), r.song.ID, src.ID, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	gs.gone.Store(&src.ID)
	r.run(r.q)
	rec := r.waitStatus(id, store.RecordingFailed)
	if take := rec.Takes[0]; take.Status != store.TakeFailed || !strings.Contains(take.Error, "gone") {
		t.Fatalf("take %+v, want it failed for the take that is gone", take)
	}
	if n := r.w.retakeCalls(); n != 0 {
		t.Fatalf("the worker was asked %d times for a retake of nothing", n)
	}

	// The loop goes on to the next recording.
	if next := r.done(1); next.Takes[0].WorkerRef != "w2" {
		t.Fatalf("next recording %+v", next)
	}
}

func TestRetake_WorkerRefuses_Fails(t *testing.T) {
	for name, refusal := range map[string]*StatusError{
		// The music service restarted and knows the take no more.
		"take lost":     {Code: 404, Message: "no such take"},
		"another model": {Code: 400, Message: "Retake requires Flash"},
		"still running": {Code: 409, Message: "take is still running: stop it first"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.run(r.q)
			src := r.done(1).Takes[0]
			r.w.retakeErrs = []error{refusal}
			id, err := r.q.Retake(t.Context(), r.song.ID, src.ID, 30, 1)
			if err != nil {
				t.Fatal(err)
			}
			rec := r.waitStatus(id, store.RecordingFailed)
			if !strings.Contains(rec.Takes[0].Error, refusal.Message) || r.w.retakeCalls() != 1 {
				t.Fatalf("take %+v after %d calls, want it failed with the worker's reason after 1", rec.Takes[0], r.w.retakeCalls())
			}
		})
	}
}

func TestRetake_MacRendersSomethingElse_WaitedFor(t *testing.T) {
	r := newRig(t)
	// Asked more often than a failing worker is: this refusal passes by itself.
	r.o.MaxTries = 2
	r.q = r.queue()
	r.run(r.q)
	src := r.done(1).Takes[0]
	busy := &StatusError{Code: 400, Message: "Pause the running version first"}
	r.w.retakeErrs = []error{busy, busy, busy, busy, busy}
	id, err := r.q.Retake(t.Context(), r.song.ID, src.ID, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	r.waitSent(id)
	if n := r.w.retakeCalls(); n != 6 {
		t.Fatalf("retake calls %d, want 5 not taken and 1 taken", n)
	}
	if rec := r.recording(id); rec.Status != store.RecordingRunning || rec.Takes[0].Status == store.TakeFailed {
		t.Fatalf("after the waiting: %+v", rec)
	}
	r.w.finish("w2", "audio")
	r.waitStatus(id, store.RecordingDone)
}
