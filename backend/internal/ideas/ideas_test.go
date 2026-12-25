package ideas

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// writer answers each call with what the test sends on answers, and tells on asked that a call arrived.
type writer struct {
	asked   chan studio.IdeasRequest
	answers chan answer
}

type answer struct {
	texts []string
	err   error
}

func (w *writer) Ideas(ctx context.Context, req studio.IdeasRequest) ([]string, error) {
	w.asked <- req
	select {
	case a := <-w.answers:
		return a.texts, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// sets is the database's part, in memory and on the test's clock.
type sets struct {
	mu    sync.Mutex
	clock *clock
	sets  []store.Ideas // oldest first
	songs []store.Song
}

func (s *sets) AddIdeas(_ context.Context, texts []string) (store.Ideas, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := store.Ideas{Seq: int64(len(s.sets) + 1), Texts: texts, CreatedAt: s.clock.now()}
	s.sets = append(s.sets, set)
	return set, nil
}

func (s *sets) RecentIdeas(_ context.Context, limit int) ([]store.Ideas, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.sets)
	slices.Reverse(out)
	return out[:min(limit, len(out))], nil
}

func (s *sets) Songs(context.Context) ([]store.Song, error) { return s.songs, nil }

type fixture struct {
	svc   *Service
	st    *sets
	w     *writer
	clock *clock
}

func setup(t *testing.T) fixture {
	t.Helper()
	w := &writer{asked: make(chan studio.IdeasRequest), answers: make(chan answer)}
	c := &clock{at: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}
	st := &sets{clock: c, songs: []store.Song{{ID: "1"}, {ID: "2", Title: "Nachtzug nach Chur"}}}
	ctx, cancel := context.WithCancel(context.Background())
	svc := New(ctx, st, w, slog.New(slog.DiscardHandler))
	svc.now = c.now
	t.Cleanup(func() { cancel(); svc.Wait() })
	return fixture{svc: svc, st: st, w: w, clock: c}
}

func current(t *testing.T, f fixture) api.IdeaSet {
	t.Helper()
	set, err := f.svc.Current(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// after asks for a set newer than seq in the background.
func after(t *testing.T, f fixture, seq int64) <-chan api.IdeaSet {
	t.Helper()
	got := make(chan api.IdeaSet, 1)
	go func() {
		set, err := f.svc.After(waittest.Context(t), seq)
		if err != nil {
			t.Errorf("After(%d): %v", seq, err)
		}
		got <- set
	}()
	return got
}

// idle waits until no writing runs.
func idle(t *testing.T, f fixture) {
	t.Helper()
	waittest.For(t, "the writing to end", func() bool {
		f.svc.mu.Lock()
		defer f.svc.mu.Unlock()
		return f.svc.writing == nil
	})
}

func TestFirstOpeningWritesASet(t *testing.T) {
	f := setup(t)
	first := current(t, f)
	if first.Seq != 0 || first.Ideas == nil || len(first.Ideas) != 0 || !first.Refreshing {
		t.Fatalf("before any set: %#v, want an empty set that is refreshing", first)
	}
	req := waittest.Recv(t, "the writer to be asked", f.w.asked)
	if len(req.Recent) != 0 || !slices.Equal(req.Titles, []string{"Nachtzug nach Chur"}) || !req.Day.Equal(f.clock.now()) {
		t.Errorf("request %#v, want no earlier ideas, the one song that has a title, and today", req)
	}
	// Opening the app again meanwhile starts no second writing: the writer would be asked again.
	if again := current(t, f); !again.Refreshing {
		t.Errorf("while writing: %#v, want refreshing", again)
	}
	got := after(t, f, first.Seq)
	f.w.answers <- answer{texts: []string{"a", "b", "c"}}
	set := waittest.Recv(t, "the new set", got)
	if set.Seq == 0 || !slices.Equal(set.Ideas, []string{"a", "b", "c"}) || set.Refreshing {
		t.Fatalf("after the writing: %#v", set)
	}
	// A second writing would still sit in the writer, which nobody answers.
	ended := make(chan struct{})
	go func() {
		f.svc.Wait()
		close(ended)
	}()
	waittest.Done(t, "every writing to end", ended)
}

func TestASetIsKeptForAnHour(t *testing.T) {
	f := setup(t)
	old, err := f.st.AddIdeas(t.Context(), []string{"alt"})
	if err != nil {
		t.Fatal(err)
	}

	f.clock.add(MaxAge - time.Second)
	if set := current(t, f); set.Seq != old.Seq || set.Refreshing {
		t.Fatalf("within the hour: %#v, want the stored set and no writing", set)
	}
	// After starts no writing either: with none running it answers at once.
	if set := waittest.Recv(t, "After with nothing being written", after(t, f, old.Seq)); set.Seq != old.Seq || set.Refreshing {
		t.Errorf("After within the hour: %#v", set)
	}

	f.clock.add(time.Second)
	set := current(t, f)
	if set.Seq != old.Seq || !slices.Equal(set.Ideas, []string{"alt"}) || !set.Refreshing {
		t.Fatalf("after the hour: %#v, want the stored set shown while a new one is written", set)
	}
	if req := waittest.Recv(t, "the writer to be asked", f.w.asked); !slices.Equal(req.Recent, []string{"alt"}) {
		t.Errorf("earlier ideas in the request: %q", req.Recent)
	}
	got := after(t, f, old.Seq)
	f.w.answers <- answer{texts: []string{"neu"}}
	if next := waittest.Recv(t, "the new set", got); next.Seq <= old.Seq || !slices.Equal(next.Ideas, []string{"neu"}) {
		t.Errorf("new set: %#v", next)
	}
	idle(t, f)
	// The new set is fresh: the next opening writes nothing.
	if set := current(t, f); set.Refreshing {
		t.Errorf("right after a new set: %#v, want no writing", set)
	}
}

func TestAFailedWritingRests(t *testing.T) {
	f := setup(t)
	first := current(t, f)
	waittest.Recv(t, "the writer to be asked", f.w.asked)
	got := after(t, f, first.Seq)
	f.w.answers <- answer{err: errors.New("no key")}
	// The wait ends without a set.
	if set := waittest.Recv(t, "After to give up", got); set.Seq != 0 || set.Refreshing {
		t.Fatalf("after a failed writing: %#v", set)
	}
	idle(t, f)

	f.clock.add(retryAfter - time.Second)
	if set := current(t, f); set.Refreshing {
		t.Fatalf("right after a failure: %#v, want no new writing yet", set)
	}
	f.clock.add(time.Second)
	if set := current(t, f); !set.Refreshing {
		t.Fatalf("once rested: %#v, want a new writing", set)
	}
	waittest.Recv(t, "the writer to be asked again", f.w.asked)
	f.w.answers <- answer{texts: []string{"a"}}
	idle(t, f)
	if set := current(t, f); !slices.Equal(set.Ideas, []string{"a"}) || set.Refreshing {
		t.Errorf("after the second writing: %#v", set)
	}
}

func TestAfterEndsWithItsRequest(t *testing.T) {
	f := setup(t)
	first := current(t, f)
	waittest.Recv(t, "the writer to be asked", f.w.asked)
	ctx, cancel := context.WithCancel(t.Context())
	failed := make(chan error, 1)
	go func() {
		_, err := f.svc.After(ctx, first.Seq)
		failed <- err
	}()
	cancel()
	if err := waittest.Recv(t, "After to return", failed); !errors.Is(err, context.Canceled) {
		t.Errorf("After with its request gone: %v, want context.Canceled", err)
	}
	// The writing itself goes on: it was not the request's.
	f.w.answers <- answer{texts: []string{"a"}}
	idle(t, f)
	if set := current(t, f); !slices.Equal(set.Ideas, []string{"a"}) {
		t.Errorf("the set written meanwhile: %#v", set)
	}
}
