package cover

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

// fakeImager is the image service. Unless told otherwise it answers at once with a small jpeg that names the call.
type fakeImager struct {
	mu   sync.Mutex
	reqs []api.ImageRequest
	// answer, when set, is what the n-th call (from 1) returns.
	answer func(ctx context.Context, n int, req api.ImageRequest) (api.Image, error)
	// hold, when set, keeps every call until a token arrives, the channel is closed or, unless deaf, its ctx ends.
	hold chan struct{}
	deaf bool
	// entered gets the number of every call as it arrives.
	entered chan int
}

func newFakeImager() *fakeImager { return &fakeImager{entered: make(chan int, 64)} }

func picture(n int) api.Image {
	return api.Image{Data: fmt.Appendf(nil, "picture %d", n), Mime: "image/jpeg", Model: "paint-1", CostNanoUSD: 40_000_000}
}

func (f *fakeImager) Make(ctx context.Context, req api.ImageRequest) (api.Image, error) {
	f.mu.Lock()
	req.Base = bytes.Clone(req.Base)
	f.reqs = append(f.reqs, req)
	n, hold, deaf, answer := len(f.reqs), f.hold, f.deaf, f.answer
	f.mu.Unlock()
	f.entered <- n
	switch {
	case hold == nil:
	case deaf:
		<-hold
	default:
		select {
		case <-hold:
		case <-ctx.Done():
			return api.Image{}, ctx.Err()
		}
	}
	if answer != nil {
		return answer(ctx, n, req)
	}
	return picture(n), nil
}

func (f *fakeImager) calls() []api.ImageRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]api.ImageRequest(nil), f.reqs...)
}

// looked is one call to the looker.
type looked struct {
	songID, mime, lettering string
	img                     []byte
}

// fakeLooker reads "" and hue 212 unless told otherwise.
type fakeLooker struct {
	mu     sync.Mutex
	looks  []looked
	answer func(l looked) (string, int, error)
	// hold, when set, keeps every look until a token arrives, the channel is closed or its ctx ends.
	hold    chan struct{}
	entered chan int
}

func newFakeLooker() *fakeLooker { return &fakeLooker{entered: make(chan int, 64)} }

func (f *fakeLooker) Look(ctx context.Context, songID string, img []byte, mime, lettering string) (string, int, error) {
	l := looked{songID: songID, mime: mime, lettering: lettering, img: bytes.Clone(img)}
	f.mu.Lock()
	f.looks = append(f.looks, l)
	n, hold, answer := len(f.looks), f.hold, f.answer
	f.mu.Unlock()
	f.entered <- n
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return "", 0, ctx.Err()
		}
	}
	if answer != nil {
		return answer(l)
	}
	return "", 212, nil
}

func (f *fakeLooker) calls() []looked {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]looked(nil), f.looks...)
}

// counter is a Notifier that counts.
type counter struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *counter) Changed(songID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	c.n[songID]++
}

func (c *counter) count(songID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[songID]
}

// hookStore lets a test step in at a point of the painter's work. The hooks are set before the loop starts.
type hookStore struct {
	*store.Store
	// claimed runs after a cover was claimed, updated after one was stored.
	claimed func(c store.Cover)
	updated func(c store.Cover)
	// addItem, when set, is what adding a card answers.
	addItem error
}

func (h *hookStore) ClaimCover(ctx context.Context) (store.Cover, bool, error) {
	c, ok, err := h.Store.ClaimCover(ctx)
	if ok && err == nil && h.claimed != nil {
		h.claimed(c)
	}
	return c, ok, err
}

func (h *hookStore) UpdateCover(ctx context.Context, c store.Cover) error {
	err := h.Store.UpdateCover(ctx, c)
	if err == nil && h.updated != nil {
		h.updated(c)
	}
	return err
}

func (h *hookStore) AddItem(ctx context.Context, it store.Item) (store.Item, error) {
	if h.addItem != nil {
		return store.Item{}, h.addItem
	}
	return h.Store.AddItem(ctx, it)
}

// fast keeps the loop from waiting on anything but the fakes.
var fast = Options{RetryPause: time.Millisecond}

type rig struct {
	t  *testing.T
	st *store.Store
	// through is the store the painter gets when a test puts something before st; o its options. Both count for
	// the painters built after they were set.
	through Store
	o       Options
	img     *fakeImager
	look    *fakeLooker
	n       *counter
	dir     string
	p       *Painter
	song    store.Song
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	r := &rig{t: t, st: st, o: fast, img: newFakeImager(), look: newFakeLooker(), n: &counter{}, dir: dir}
	r.p = r.painter()
	r.song = r.newSong()
	return r
}

func (r *rig) painter() *Painter {
	var st Store = r.st
	if r.through != nil {
		st = r.through
	}
	return New(st, r.img, r.look, r.n, r.dir, slog.New(slog.DiscardHandler), r.o)
}

func (r *rig) newSong() store.Song {
	r.t.Helper()
	song, err := r.st.CreateSong(r.t.Context(), "Nachtzug")
	if err != nil {
		r.t.Fatal(err)
	}
	return song
}

// run starts p's loop and returns what stops it and waits for its return.
func (r *rig) run(p *Painter) (stop func()) {
	r.t.Helper()
	ctx, cancel := context.WithCancel(r.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := p.Run(ctx); err != nil {
			r.t.Errorf("Run: %v", err)
		}
	}()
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

func (r *rig) paint(songID string, req api.CoverRequest) string {
	r.t.Helper()
	id, err := r.p.Paint(r.t.Context(), songID, req)
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

// paintNew queues a new picture for the rig's song.
func (r *rig) paintNew() string {
	r.t.Helper()
	return r.paint(r.song.ID, api.CoverRequest{Summary: "Ein Zug in der Nacht", Prompt: "a night train, oil painting"})
}

func (r *rig) cover(id string) store.Cover {
	r.t.Helper()
	c, err := r.st.Cover(r.t.Context(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

// waitStatus waits for the cover to reach that status and returns it.
func (r *rig) waitStatus(id, status string) store.Cover {
	r.t.Helper()
	waittest.For(r.t, "cover "+status, func() bool {
		c, err := r.st.Cover(r.t.Context(), id)
		return err == nil && c.Status == status
	})
	return r.cover(id)
}

func (r *rig) current(songID string) string {
	r.t.Helper()
	song, err := r.st.Song(r.t.Context(), songID)
	if err != nil {
		r.t.Fatal(err)
	}
	return song.CoverID
}

// files lists what the covers' directory holds.
func (r *rig) files() []string {
	r.t.Helper()
	entries, err := os.ReadDir(filepath.Join(r.dir, "covers"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// noFile fails when anything of that cover is on disk, whole or in part.
func (r *rig) noFile(id string) {
	r.t.Helper()
	for _, name := range r.files() {
		if strings.HasPrefix(name, id) {
			r.t.Errorf("file %s of cover %s is on disk", name, id)
		}
	}
}

func (r *rig) read(name string) []byte {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(r.dir, filepath.FromSlash(name)))
	if err != nil {
		r.t.Fatal(err)
	}
	return data
}

// settle paints a picture for a song of its own and waits for it: the loop works one cover at a time, so
// whatever it had before is over by then, and what it skipped it could have taken.
func (r *rig) settle() store.Cover {
	r.t.Helper()
	id := r.paint(r.newSong().ID, api.CoverRequest{Prompt: "settle"})
	return r.waitStatus(id, store.CoverDone)
}

func TestPaint_NewPicture(t *testing.T) {
	r := newRig(t)
	r.look.answer = func(looked) (string, int, error) { return "", 212, nil }
	stop := r.run(r.p)
	id := r.paintNew()

	c := r.waitStatus(id, store.CoverDone)
	name := api.CoverName(id, "jpg")
	if c.File != name || !c.HasImage || c.Model != "paint-1" || c.CostNanoUSD != 40_000_000 || c.Read != "" || c.Hue != 212 || c.Error != "" {
		t.Errorf("cover = %+v", c)
	}
	if c.Summary != "Ein Zug in der Nacht" || c.Prompt != "a night train, oil painting" || c.BaseID != "" {
		t.Errorf("what was asked = %+v", c)
	}
	if got := r.read(name); string(got) != "picture 1" {
		t.Errorf("file = %q", got)
	}
	info, err := os.Stat(filepath.Join(r.dir, "covers"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("directory mode = %o, want 700", perm)
	}

	reqs := r.img.calls()
	if len(reqs) != 1 {
		t.Fatalf("image calls = %d, want 1", len(reqs))
	}
	if reqs[0].Prompt != "a night train, oil painting" || reqs[0].Lettering || reqs[0].Base != nil || reqs[0].BaseMime != "" {
		t.Errorf("image request = %+v", reqs[0])
	}
	looks := r.look.calls()
	if len(looks) != 1 {
		t.Fatalf("looks = %d, want 1", len(looks))
	}
	if l := looks[0]; l.songID != r.song.ID || string(l.img) != "picture 1" || l.mime != "image/jpeg" || l.lettering != "" {
		t.Errorf("look = %+v", l)
	}

	waittest.For(t, "the song's cover", func() bool { return r.current(r.song.ID) == id })

	thread, err := r.st.Thread(t.Context(), r.song.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Items) != 1 || thread.Items[0].Kind != store.ItemCover || thread.Items[0].Ref != id {
		t.Errorf("thread items = %+v", thread.Items)
	}

	// Queued, running, done: each visible change once, and nothing after the loop has ended.
	waittest.For(t, "three notifications", func() bool { return r.n.count(r.song.ID) >= 3 })
	stop()
	if n := r.n.count(r.song.ID); n != 3 {
		t.Errorf("notifications = %d, want 3", n)
	}
}

func TestPaint_Edit(t *testing.T) {
	r := newRig(t)
	r.img.answer = func(_ context.Context, n int, _ api.ImageRequest) (api.Image, error) {
		img := picture(n)
		if n == 1 {
			img.Mime = "image/webp"
		} else {
			img.Mime = "image/png"
		}
		return img, nil
	}
	r.run(r.p)
	base := r.paintNew()
	r.waitStatus(base, store.CoverDone)
	waittest.For(t, "the first cover current", func() bool { return r.current(r.song.ID) == base })

	id := r.paint(r.song.ID, api.CoverRequest{BaseID: base, Summary: "mit Mond", Prompt: "add a full moon"})
	c := r.waitStatus(id, store.CoverDone)
	if c.BaseID != base || c.File != api.CoverName(id, "png") {
		t.Errorf("cover = %+v", c)
	}
	if got := r.read(c.File); string(got) != "picture 2" {
		t.Errorf("file = %q", got)
	}
	reqs := r.img.calls()
	if len(reqs) != 2 {
		t.Fatalf("image calls = %d, want 2", len(reqs))
	}
	if reqs[1].Prompt != "add a full moon" || string(reqs[1].Base) != "picture 1" || reqs[1].BaseMime != "image/webp" {
		t.Errorf("edit request = %+v", reqs[1])
	}
	// Edited from the current cover: it is what the current picture was asked to become.
	waittest.For(t, "the edit current", func() bool { return r.current(r.song.ID) == id })
	if got := r.read(api.CoverName(base, "webp")); string(got) != "picture 1" {
		t.Errorf("the base changed: %q", got)
	}
}

func TestPaint_Lettering(t *testing.T) {
	r := newRig(t)
	r.look.answer = func(looked) (string, int, error) { return "NACHTZVG", 30, nil }
	r.run(r.p)
	id := r.paint(r.song.ID, api.CoverRequest{Prompt: "a night train", Lettering: "NACHTZUG"})

	c := r.waitStatus(id, store.CoverDone)
	if c.Lettering != "NACHTZUG" || c.Read != "NACHTZVG" || c.Hue != 30 {
		t.Errorf("cover = %+v", c)
	}
	if reqs := r.img.calls(); len(reqs) != 1 || !reqs[0].Lettering {
		t.Errorf("image requests = %+v", reqs)
	}
	if looks := r.look.calls(); len(looks) != 1 || looks[0].lettering != "NACHTZUG" {
		t.Errorf("looks = %+v", looks)
	}
}

func TestPaint_Validation(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	other := r.newSong()
	foreign, err := r.st.AddCover(ctx, store.Cover{SongID: other.ID, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	foreign.Status, foreign.File = store.CoverDone, api.CoverName(foreign.ID, "jpg")
	if err := r.st.UpdateCover(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	unpainted, err := r.st.AddCover(ctx, store.Cover{SongID: r.song.ID, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	// Out of the queue, so only what Paint adds is counted below.
	unpainted.Status, unpainted.Error = store.CoverFailed, "refused"
	if err := r.st.UpdateCover(ctx, unpainted); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		songID string
		req    api.CoverRequest
		want   error
	}{
		{"no prompt", r.song.ID, api.CoverRequest{Summary: "x", Prompt: " \n"}, ErrNoPrompt},
		{"unknown song", "nope", api.CoverRequest{Prompt: "x"}, store.ErrNotFound},
		{"unknown base", r.song.ID, api.CoverRequest{Prompt: "x", BaseID: "nope"}, store.ErrNotFound},
		{"base of another song", r.song.ID, api.CoverRequest{Prompt: "x", BaseID: foreign.ID}, store.ErrNotFound},
		{"base without a picture", r.song.ID, api.CoverRequest{Prompt: "x", BaseID: unpainted.ID}, ErrNoPicture},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := r.p.Paint(ctx, tc.songID, tc.req); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}

	// Nothing of the above was queued: the loop finds only what is painted now.
	r.run(r.p)
	r.settle()
	if n := len(r.img.calls()); n != 1 {
		t.Errorf("image calls = %d, want 1", n)
	}
	if n := r.n.count(r.song.ID); n != 0 {
		t.Errorf("notifications for refused requests = %d", n)
	}
}

func TestPaint_NoCard_NotPainted(t *testing.T) {
	r := newRig(t)
	boom := errors.New("disk full")
	hook := &hookStore{Store: r.st, addItem: boom}
	r.through = hook
	r.p = r.painter()

	if _, err := r.p.Paint(t.Context(), r.song.ID, api.CoverRequest{Prompt: "x"}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	thread, err := r.st.Thread(t.Context(), r.song.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Covers) != 1 || thread.Covers[0].Status != store.CoverFailed {
		t.Fatalf("covers = %+v", thread.Covers)
	}
	hook.addItem = nil
	r.run(r.p)
	r.settle()
	if n := len(r.img.calls()); n != 1 {
		t.Errorf("image calls = %d, want 1: the cover without a card was painted", n)
	}
}

func TestLookFails_KeepsTheCover(t *testing.T) {
	r := newRig(t)
	r.look.answer = func(looked) (string, int, error) { return "half read", 100, errors.New("the model is down") }
	r.run(r.p)
	id := r.paint(r.song.ID, api.CoverRequest{Prompt: "a night train", Lettering: "NACHTZUG"})

	c := r.waitStatus(id, store.CoverDone)
	if c.Read != "" || c.Hue != -1 || c.Error != "" || c.File != api.CoverName(id, "jpg") || c.Model != "paint-1" {
		t.Errorf("cover = %+v", c)
	}
	if got := r.read(c.File); string(got) != "picture 1" {
		t.Errorf("file = %q", got)
	}
	waittest.For(t, "the song's cover", func() bool { return r.current(r.song.ID) == id })
}

func TestLook_HueOutOfRange(t *testing.T) {
	r := newRig(t)
	r.look.answer = func(looked) (string, int, error) { return "NACHTZUG", 360, nil }
	r.run(r.p)
	c := r.waitStatus(r.paintNew(), store.CoverDone)
	if c.Read != "NACHTZUG" || c.Hue != -1 {
		t.Errorf("read %q hue %d, want the read kept and no colour", c.Read, c.Hue)
	}
}

func TestCurrent_NotWhenAnotherIs(t *testing.T) {
	r := newRig(t)
	r.run(r.p)
	first := r.paintNew()
	r.waitStatus(first, store.CoverDone)
	waittest.For(t, "the first cover current", func() bool { return r.current(r.song.ID) == first })

	second := r.paintNew()
	r.waitStatus(second, store.CoverDone)
	// The loop takes its next cover only after it decided about the last one.
	r.settle()
	if got := r.current(r.song.ID); got != first {
		t.Errorf("current = %s, want the first %s", got, first)
	}
}

func TestCurrent_NotWhenEditedFromAnotherThanTheCurrent(t *testing.T) {
	r := newRig(t)
	r.run(r.p)
	first := r.paintNew()
	r.waitStatus(first, store.CoverDone)
	second := r.paintNew()
	r.waitStatus(second, store.CoverDone)

	edit := r.paint(r.song.ID, api.CoverRequest{BaseID: second, Prompt: "make it snow"})
	r.waitStatus(edit, store.CoverDone)
	r.settle()
	if got := r.current(r.song.ID); got != first {
		t.Errorf("current = %s, want the first %s", got, first)
	}
	if reqs := r.img.calls(); string(reqs[2].Base) != "picture 2" {
		t.Errorf("edit base = %q", reqs[2].Base)
	}
}

func TestImageFails(t *testing.T) {
	r := newRig(t)
	r.img.answer = func(_ context.Context, n int, _ api.ImageRequest) (api.Image, error) {
		if n == 1 {
			return api.Image{}, errors.New("422: the prompt was refused")
		}
		return picture(n), nil
	}
	stop := r.run(r.p)
	id := r.paintNew()

	c := r.waitStatus(id, store.CoverFailed)
	if c.Error != "422: the prompt was refused" || c.File != "" || c.HasImage || c.Hue != -1 {
		t.Errorf("cover = %+v", c)
	}
	// Failed is written after the decision not to ask again.
	if n := len(r.img.calls()); n != 1 {
		t.Errorf("image calls = %d, want 1: a refusal is not retried", n)
	}
	r.noFile(id)
	if got := r.current(r.song.ID); got != "" {
		t.Errorf("current = %s, want none", got)
	}
	if n := len(r.look.calls()); n != 0 {
		t.Errorf("looks = %d, want 0", n)
	}
	waittest.For(t, "three notifications", func() bool { return r.n.count(r.song.ID) >= 3 })
	stop()
	if n := r.n.count(r.song.ID); n != 3 {
		t.Errorf("notifications = %d, want 3 (queued, running, failed)", n)
	}
}

// verdict is an error of the image service that says whether its request may be made again.
type verdict struct {
	error
	again bool
}

func (v verdict) Retryable() bool { return v.again }

func TestRetry_OnceWhenTheRequestWasNeverTaken(t *testing.T) {
	down := verdict{&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, true}
	t.Run("then it answers", func(t *testing.T) {
		r := newRig(t)
		r.img.answer = func(_ context.Context, n int, _ api.ImageRequest) (api.Image, error) {
			if n == 1 {
				return api.Image{}, fmt.Errorf("image service: %w", down)
			}
			return picture(n), nil
		}
		r.run(r.p)
		id := r.paintNew()
		c := r.waitStatus(id, store.CoverDone)
		if n := len(r.img.calls()); n != 2 {
			t.Errorf("image calls = %d, want 2", n)
		}
		if got := r.read(c.File); string(got) != "picture 2" {
			t.Errorf("file = %q", got)
		}
	})
	t.Run("then it fails again", func(t *testing.T) {
		r := newRig(t)
		r.img.answer = func(_ context.Context, n int, _ api.ImageRequest) (api.Image, error) {
			if n <= 3 {
				return api.Image{}, down
			}
			return picture(n), nil
		}
		r.run(r.p)
		id := r.paintNew()
		c := r.waitStatus(id, store.CoverFailed)
		if !strings.Contains(c.Error, "connection refused") {
			t.Errorf("error = %q", c.Error)
		}
		if n := len(r.img.calls()); n != 2 {
			t.Errorf("image calls = %d, want 2: one retry only", n)
		}
		r.noFile(id)
	})
}

// A request the service took may be painted and billed whatever became of the call: it is never made twice.
func TestNoRetry_OnceTheRequestWasTaken(t *testing.T) {
	lost := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"the error says so", fmt.Errorf("fetch the picture: %w", verdict{lost, false}), "connection reset"},
		{"the error says nothing", fmt.Errorf("image service: %w", lost), "connection reset"},
		{"cut short", io.ErrUnexpectedEOF, "unexpected EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.img.answer = func(_ context.Context, n int, _ api.ImageRequest) (api.Image, error) {
				if n == 1 {
					return api.Image{}, tc.err
				}
				return picture(n), nil
			}
			r.run(r.p)
			id := r.paintNew()
			c := r.waitStatus(id, store.CoverFailed)
			if !strings.Contains(c.Error, tc.want) || c.File != "" {
				t.Errorf("cover = %+v, want an error with %q", c, tc.want)
			}
			// Failed is written after the decision not to ask again.
			if n := len(r.img.calls()); n != 1 {
				t.Errorf("image calls = %d, want 1: the picture may be paid for twice", n)
			}
			r.noFile(id)
		})
	}

	t.Run("the call ran out of time", func(t *testing.T) {
		r := newRig(t)
		// Must fire: short, and the fake sits the first call out.
		r.o.CallTimeout = 10 * time.Millisecond
		r.p = r.painter()
		r.img.answer = func(ctx context.Context, n int, _ api.ImageRequest) (api.Image, error) {
			if n == 1 {
				<-ctx.Done()
				return api.Image{}, ctx.Err()
			}
			return picture(n), nil
		}
		r.run(r.p)
		id := r.paintNew()
		c := r.waitStatus(id, store.CoverFailed)
		if !strings.Contains(c.Error, "deadline exceeded") {
			t.Errorf("error = %q", c.Error)
		}
		if n := len(r.img.calls()); n != 1 {
			t.Errorf("image calls = %d, want 1: the picture may be paid for twice", n)
		}
		r.noFile(id)
	})
}

// A request that was never taken is asked again even when the wait for it used the call's time up.
func TestRetry_WhenTheCallRanOutOfTimeBeforeItWasTaken(t *testing.T) {
	r := newRig(t)
	// Must fire: short, and the fake sits the first call out.
	r.o.CallTimeout = 10 * time.Millisecond
	r.p = r.painter()
	r.img.answer = func(ctx context.Context, n int, _ api.ImageRequest) (api.Image, error) {
		if n == 1 {
			<-ctx.Done()
			return api.Image{}, verdict{ctx.Err(), true}
		}
		return picture(n), nil
	}
	r.run(r.p)
	id := r.paintNew()
	c := r.waitStatus(id, store.CoverDone)
	if n := len(r.img.calls()); n != 2 {
		t.Errorf("image calls = %d, want 2", n)
	}
	if got := r.read(c.File); string(got) != "picture 2" {
		t.Errorf("file = %q", got)
	}
}

func TestBadPicture_Fails(t *testing.T) {
	for _, tc := range []struct {
		name string
		img  api.Image
		want string
	}{
		{"gif", api.Image{Data: []byte("GIF89a"), Mime: "image/gif"}, "image/gif"},
		{"no mime", api.Image{Data: []byte("x")}, "not a jpeg"},
		{"a path as mime", api.Image{Data: []byte("x"), Mime: "image/../../x"}, "not a jpeg"},
		{"empty", api.Image{Mime: "image/png"}, "empty"},
		{"too large", api.Image{Data: make([]byte, MaxBytes+1), Mime: "image/png"}, "more than"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.img.answer = func(_ context.Context, n int, _ api.ImageRequest) (api.Image, error) {
				if n == 1 {
					return tc.img, nil
				}
				return picture(n), nil
			}
			r.run(r.p)
			id := r.paintNew()
			c := r.waitStatus(id, store.CoverFailed)
			if !strings.Contains(c.Error, tc.want) || c.File != "" {
				t.Errorf("cover = %+v, want an error with %q", c, tc.want)
			}
			if n := len(r.img.calls()); n != 1 {
				t.Errorf("image calls = %d, want 1", n)
			}
			if n := len(r.look.calls()); n != 0 {
				t.Errorf("looks = %d, want 0", n)
			}
			if files := r.files(); len(files) != 0 {
				t.Errorf("files = %v, want none", files)
			}
		})
	}
}

func TestLargestPicture_Kept(t *testing.T) {
	r := newRig(t)
	r.img.answer = func(context.Context, int, api.ImageRequest) (api.Image, error) {
		return api.Image{Data: make([]byte, MaxBytes), Mime: "image/png"}, nil
	}
	r.run(r.p)
	c := r.waitStatus(r.paintNew(), store.CoverDone)
	info, err := os.Stat(filepath.Join(r.dir, filepath.FromSlash(c.File)))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != MaxBytes {
		t.Errorf("size = %d, want %d", info.Size(), MaxBytes)
	}
}

func TestFile_AppearsOnlyWhole(t *testing.T) {
	r := newRig(t)
	// A picture a crash left half-written is cleared away at the start.
	if err := os.MkdirAll(filepath.Join(r.dir, "covers"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "covers", "old.jpg.123.part"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	r.img.hold = make(chan struct{})
	r.img.answer = func(context.Context, int, api.ImageRequest) (api.Image, error) {
		return api.Image{Data: data, Mime: "image/png"}, nil
	}
	r.look.hold = make(chan struct{})
	r.run(r.p)
	id := r.paintNew()

	waittest.Recv(t, "the image call", r.img.entered)
	if files := r.files(); len(files) != 0 {
		t.Errorf("files while the picture is made = %v, want none", files)
	}
	close(r.img.hold)

	// The look comes after the write: the directory holds the picture under its name, all of it, and nothing else.
	waittest.Recv(t, "the look", r.look.entered)
	name := api.CoverName(id, "png")
	if files := r.files(); len(files) != 1 || "covers/"+files[0] != name {
		t.Fatalf("files = %v, want only %s", files, name)
	}
	if got := r.read(name); !bytes.Equal(got, data) {
		t.Errorf("file has %d bytes, want the %d sent", len(got), len(data))
	}
	info, err := os.Stat(filepath.Join(r.dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("file mode = %o, want 600", perm)
	}
	if c := r.cover(id); c.Status != store.CoverRunning || c.File != "" {
		t.Errorf("cover before the look ended = %+v", c)
	}
	close(r.look.hold)
	r.waitStatus(id, store.CoverDone)
}

func TestEdit_BaseFileGone_Fails(t *testing.T) {
	r := newRig(t)
	r.run(r.p)
	base := r.paintNew()
	c := r.waitStatus(base, store.CoverDone)
	// Settled first, so the loop is done with the base before its file goes.
	r.settle()
	if err := os.Remove(filepath.Join(r.dir, filepath.FromSlash(c.File))); err != nil {
		t.Fatal(err)
	}

	id := r.paint(r.song.ID, api.CoverRequest{BaseID: base, Prompt: "add a full moon"})
	failed := r.waitStatus(id, store.CoverFailed)
	if !strings.Contains(failed.Error, "the cover to edit") {
		t.Errorf("error = %q", failed.Error)
	}
	if n := len(r.img.calls()); n != 2 {
		t.Errorf("image calls = %d, want 2: an edit without its base is not asked for", n)
	}
}

func TestCancel_Queued(t *testing.T) {
	r := newRig(t)
	id := r.paintNew()
	if err := r.p.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	if c := r.cover(id); c.Status != store.CoverCancelled {
		t.Fatalf("status = %s, want cancelled", c.Status)
	}
	if n := r.n.count(r.song.ID); n != 2 {
		t.Errorf("notifications = %d, want 2 (queued, cancelled)", n)
	}

	r.run(r.p)
	r.settle()
	reqs := r.img.calls()
	if len(reqs) != 1 || reqs[0].Prompt != "settle" {
		t.Errorf("image requests = %+v, want only the one painted after", reqs)
	}
	if c := r.cover(id); c.Status != store.CoverCancelled {
		t.Errorf("status = %s, want cancelled", c.Status)
	}
}

func TestCancel_NothingToCancel(t *testing.T) {
	r := newRig(t)
	r.run(r.p)
	id := r.paintNew()
	r.waitStatus(id, store.CoverDone)
	r.settle()
	before := r.n.count(r.song.ID)
	if err := r.p.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	if c := r.cover(id); c.Status != store.CoverDone {
		t.Errorf("status = %s, want done", c.Status)
	}
	if n := r.n.count(r.song.ID); n != before {
		t.Errorf("notifications = %d, want %d: nothing changed", n, before)
	}
}

func TestCancel_WhileThePictureIsMade(t *testing.T) {
	r := newRig(t)
	r.img.hold = make(chan struct{})
	r.run(r.p)
	id := r.paintNew()
	queued := r.paintNew()

	waittest.Recv(t, "the image call", r.img.entered)
	if c := r.cover(id); c.Status != store.CoverRunning {
		t.Fatalf("status = %s, want running", c.Status)
	}
	before := r.n.count(r.song.ID)
	if err := r.p.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	if n := r.n.count(r.song.ID); n != before+1 {
		t.Errorf("notifications = %d, want %d", n, before+1)
	}

	// The held call was interrupted, or the loop would never reach the next cover.
	other := r.paint(r.newSong().ID, api.CoverRequest{Prompt: "after"})
	if n := waittest.Recv(t, "the next image call", r.img.entered); n != 2 {
		t.Fatalf("image call %d, want the second", n)
	}
	r.img.hold <- struct{}{}
	r.waitStatus(other, store.CoverDone)

	for _, cancelled := range []string{id, queued} {
		if c := r.cover(cancelled); c.Status != store.CoverCancelled || c.File != "" {
			t.Errorf("cover = %+v, want cancelled without a picture", c)
		}
		r.noFile(cancelled)
	}
	reqs := r.img.calls()
	if len(reqs) != 2 || reqs[1].Prompt != "after" {
		t.Errorf("image requests = %+v", reqs)
	}
	if got := r.current(r.song.ID); got != "" {
		t.Errorf("current = %s, want none", got)
	}
}

func TestCancel_AnotherSong_LeavesThePictureBeingMade(t *testing.T) {
	r := newRig(t)
	r.img.hold = make(chan struct{})
	r.run(r.p)
	id := r.paintNew()
	other := r.newSong()
	theirs := r.paint(other.ID, api.CoverRequest{Prompt: "theirs"})

	waittest.Recv(t, "the image call", r.img.entered)
	if err := r.p.Cancel(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	close(r.img.hold)
	r.waitStatus(id, store.CoverDone)
	r.settle()
	if c := r.cover(theirs); c.Status != store.CoverCancelled {
		t.Errorf("status = %s, want cancelled", c.Status)
	}
	if reqs := r.img.calls(); len(reqs) != 2 || reqs[1].Prompt != "settle" {
		t.Errorf("image requests = %+v", reqs)
	}
}

func TestCancel_PictureArrivesAnyway_ThrownAway(t *testing.T) {
	r := newRig(t)
	// A service that does not hear the interruption and delivers.
	r.img.hold, r.img.deaf = make(chan struct{}), true
	r.run(r.p)
	id := r.paintNew()

	waittest.Recv(t, "the image call", r.img.entered)
	if err := r.p.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	close(r.img.hold)
	settled := r.settle()

	if c := r.cover(id); c.Status != store.CoverCancelled || c.File != "" {
		t.Errorf("cover = %+v, want cancelled without a picture", c)
	}
	r.noFile(id)
	looks := r.look.calls()
	if len(looks) != 1 || string(looks[0].img) != string(r.read(settled.File)) {
		t.Errorf("looks = %d, want only the one of the cover painted after", len(looks))
	}
	if got := r.current(r.song.ID); got != "" {
		t.Errorf("current = %s, want none", got)
	}
}

func TestCancel_WhileThePictureIsLookedAt_RemovesTheFile(t *testing.T) {
	r := newRig(t)
	r.look.hold = make(chan struct{})
	r.run(r.p)
	id := r.paintNew()

	waittest.Recv(t, "the look", r.look.entered)
	name := api.CoverName(id, "jpg")
	if got := r.read(name); string(got) != "picture 1" {
		t.Fatalf("file = %q", got)
	}
	if err := r.p.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	waittest.For(t, "the file removed", func() bool {
		_, err := os.Stat(filepath.Join(r.dir, filepath.FromSlash(name)))
		return errors.Is(err, os.ErrNotExist)
	})
	close(r.look.hold)
	r.settle()
	if c := r.cover(id); c.Status != store.CoverCancelled || c.File != "" {
		t.Errorf("cover = %+v, want cancelled without a picture", c)
	}
	if got := r.current(r.song.ID); got != "" {
		t.Errorf("current = %s, want none", got)
	}
}

func TestCancel_BetweenClaimAndWork_NotPainted(t *testing.T) {
	r := newRig(t)
	hook := &hookStore{Store: r.st}
	r.through = hook
	r.p = r.painter()
	p := r.p
	var once sync.Once
	hook.claimed = func(c store.Cover) {
		once.Do(func() {
			if err := p.Cancel(context.Background(), c.SongID); err != nil {
				t.Errorf("Cancel: %v", err)
			}
		})
	}
	id := r.paintNew()
	r.run(r.p)
	r.settle()

	if c := r.cover(id); c.Status != store.CoverCancelled {
		t.Errorf("status = %s, want cancelled", c.Status)
	}
	if reqs := r.img.calls(); len(reqs) != 1 || reqs[0].Prompt != "settle" {
		t.Errorf("image requests = %+v, want only the one painted after", reqs)
	}
}

func TestSongDeleted_WhileThePictureIsMade(t *testing.T) {
	r := newRig(t)
	r.img.hold = make(chan struct{})
	r.run(r.p)
	id := r.paintNew()

	waittest.Recv(t, "the image call", r.img.entered)
	if err := r.st.DeleteSong(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	close(r.img.hold)
	settled := r.settle()

	if _, err := r.st.Cover(t.Context(), id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("cover of the deleted song: err = %v, want not found", err)
	}
	// The picture did arrive, and was written: the look is the proof. Nothing of it is left.
	if n := len(r.look.calls()); n != 2 {
		t.Errorf("looks = %d, want 2", n)
	}
	if files := r.files(); len(files) != 1 || "covers/"+files[0] != settled.File {
		t.Errorf("files = %v, want only %s", files, settled.File)
	}
}

func TestSongDeleted_AfterTheCoverWasStored(t *testing.T) {
	r := newRig(t)
	hook := &hookStore{Store: r.st}
	r.through = hook
	r.p = r.painter()
	songID := r.song.ID
	st := r.st
	var once sync.Once
	stored := make(chan store.Cover, 1)
	hook.updated = func(c store.Cover) {
		once.Do(func() {
			// The delete lists the song's files before this picture has its name, then drops the rows.
			if err := st.DeleteSong(context.Background(), songID); err != nil {
				t.Errorf("DeleteSong: %v", err)
			}
			stored <- c
		})
	}
	r.run(r.p)
	id := r.paintNew()

	c := waittest.Recv(t, "the cover stored", stored)
	if c.ID != id || c.Status != store.CoverDone {
		t.Fatalf("stored = %+v", c)
	}
	settled := r.settle()
	if files := r.files(); len(files) != 1 || "covers/"+files[0] != settled.File {
		t.Errorf("files = %v, want only %s", files, settled.File)
	}
}

func TestRestart_RequeuesTheCoverInFlight(t *testing.T) {
	r := newRig(t)
	r.img.hold = make(chan struct{})
	stop := r.run(r.p)
	id := r.paintNew()

	waittest.Recv(t, "the image call", r.img.entered)
	// Returns although the service never answered: the hang guard in stop is the bound.
	stop()
	if c := r.cover(id); c.Status != store.CoverRunning || c.File != "" {
		t.Fatalf("cover after the shutdown = %+v, want running without a picture", c)
	}
	r.noFile(id)

	close(r.img.hold)
	r.run(r.painter())
	c := r.waitStatus(id, store.CoverDone)
	if got := r.read(c.File); string(got) != "picture 2" {
		t.Errorf("file = %q", got)
	}
	if n := len(r.img.calls()); n != 2 {
		t.Errorf("image calls = %d, want 2", n)
	}
	waittest.For(t, "the song's cover", func() bool { return r.current(r.song.ID) == id })
}

func TestRun_OldestFirstOneAtATime(t *testing.T) {
	r := newRig(t)
	r.img.hold = make(chan struct{})
	first := r.paint(r.song.ID, api.CoverRequest{Prompt: "first"})
	second := r.paint(r.song.ID, api.CoverRequest{Prompt: "second"})
	r.run(r.p)

	if n := waittest.Recv(t, "the first image call", r.img.entered); n != 1 {
		t.Fatalf("image call %d, want the first", n)
	}
	if c := r.cover(second); c.Status != store.CoverQueued {
		t.Errorf("second = %s while the first is made, want queued", c.Status)
	}
	r.img.hold <- struct{}{}
	waittest.Recv(t, "the second image call", r.img.entered)
	if c := r.cover(first); c.Status != store.CoverDone {
		t.Errorf("first = %s when the second starts, want done", c.Status)
	}
	r.img.hold <- struct{}{}
	r.waitStatus(second, store.CoverDone)
	reqs := r.img.calls()
	if len(reqs) != 2 || reqs[0].Prompt != "first" || reqs[1].Prompt != "second" {
		t.Errorf("image requests = %+v", reqs)
	}
	if got := r.current(r.song.ID); got != first {
		t.Errorf("current = %s, want the first %s", got, first)
	}
}

func TestRun_ReturnsWhenIdle(t *testing.T) {
	r := newRig(t)
	stop := r.run(r.p)
	stop()
}

func TestOptionsDefaults(t *testing.T) {
	o := Options{}.withDefaults()
	if o.CallTimeout != 3*time.Minute || o.LookTimeout != time.Minute || o.RetryPause != 2*time.Second {
		t.Errorf("defaults = %+v", o)
	}
	set := Options{CallTimeout: time.Second, LookTimeout: 2 * time.Second, RetryPause: 3 * time.Second}
	if got := set.withDefaults(); got != set {
		t.Errorf("set options changed: %+v", got)
	}
}

func TestRetryable(t *testing.T) {
	dns := &net.DNSError{Err: "no such host", Name: "img.example"}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{verdict{dns, true}, true},
		{fmt.Errorf("make: %w", verdict{dns, true}), true},
		{verdict{dns, false}, false},
		{dns, false},
		{context.DeadlineExceeded, false},
		{errors.New("403: no credit"), false},
		{context.Canceled, false},
	} {
		if got := retryable(tc.err); got != tc.want {
			t.Errorf("retryable(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
