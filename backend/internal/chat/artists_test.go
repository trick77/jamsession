package chat

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// fakeWriter rewrites a profile through fn and keeps what it was asked.
type fakeWriter struct {
	mu   sync.Mutex
	reqs []studio.ArtistRequest
	fn   func(ctx context.Context, req studio.ArtistRequest) (store.Artist, error)
}

func (f *fakeWriter) ArtistProfile(ctx context.Context, req studio.ArtistRequest) (store.Artist, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	return f.fn(ctx, req)
}

func (f *fakeWriter) requests() []studio.ArtistRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reqs)
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestArtists_Change(t *testing.T) {
	ctx := t.Context()
	db := openStore(t)
	first, err := db.CreateSong(ctx, "Die Pendler")
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.CreateSong(ctx, "Die Pendler")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(db.SetTitle(ctx, first.ID, "Komm heim"), db.SetTitle(ctx, second.ID, "Linie 31")); err != nil {
		t.Fatal(err)
	}
	stranger, err := db.CreateSong(ctx, "Schon Da")
	if err != nil {
		t.Fatal(err)
	}

	w := &fakeWriter{fn: func(_ context.Context, req studio.ArtistRequest) (store.Artist, error) {
		a := req.Artist
		a.ID = "someone else" // whatever the writer answers, the artist asked about is the one stored
		a.Sound, a.Hue = "Rauer Gesang, viel Gitarre.", 28
		return a, nil
	}}
	note := &fakeNotifier{}
	artists := NewArtists(db, w, note)

	if err := artists.Change(ctx, first.ArtistID, "  klingt rauer, mehr Gitarre  "); err != nil {
		t.Fatal(err)
	}
	got, err := db.Artist(ctx, first.ArtistID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Die Pendler" || got.Sound != "Rauer Gesang, viel Gitarre." || got.Hue != 28 {
		t.Errorf("stored artist %+v", got)
	}
	reqs := w.requests()
	if len(reqs) != 1 || reqs[0].Text != "klingt rauer, mehr Gitarre" || reqs[0].Artist.ID != first.ArtistID || reqs[0].Artist.Name != "Die Pendler" {
		t.Fatalf("writer asked %+v", reqs)
	}
	titles := slices.Sorted(slices.Values(reqs[0].Songs))
	if !slices.Equal(titles, []string{"Komm heim", "Linie 31"}) {
		t.Errorf("songs passed %q", reqs[0].Songs)
	}
	// The artist's songs show the name and the colour: their watchers are told, nobody else's.
	if note.count(first.ID) != 1 || note.count(second.ID) != 1 || note.count(stranger.ID) != 0 {
		t.Errorf("notified %d %d %d", note.count(first.ID), note.count(second.ID), note.count(stranger.ID))
	}

	t.Run("a name another artist has", func(t *testing.T) {
		w.fn = func(_ context.Context, req studio.ArtistRequest) (store.Artist, error) {
			a := req.Artist
			a.Name, a.Look = "schon da", "Alles in Rot."
			return a, nil
		}
		err := artists.Change(ctx, first.ArtistID, "nenn sie Schon Da")
		if !errors.Is(err, store.ErrTaken) {
			t.Fatalf("err %v, want store.ErrTaken", err)
		}
		got, err := db.Artist(ctx, first.ArtistID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != "Die Pendler" || got.Look != "" {
			t.Errorf("a refused change was stored: %+v", got)
		}
		if note.count(first.ID) != 1 {
			t.Errorf("notified of a change that was refused")
		}
	})

	t.Run("refused before the writer is asked", func(t *testing.T) {
		before := len(w.requests())
		if err := artists.Change(ctx, first.ArtistID, " \n "); !errors.Is(err, ErrEmpty) {
			t.Errorf("empty text: %v", err)
		}
		if err := artists.Change(ctx, "nope", "rauer"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("unknown artist: %v", err)
		}
		if len(w.requests()) != before {
			t.Errorf("the writer was asked")
		}
	})

	t.Run("the writer fails", func(t *testing.T) {
		w.fn = func(context.Context, studio.ArtistRequest) (store.Artist, error) {
			return store.Artist{}, errors.New("upstream down")
		}
		if err := NewArtists(db, w, nil).Change(ctx, first.ArtistID, "rauer"); err == nil {
			t.Error("no error")
		}
	})
}

// Two changes of one artist must not each start from the profile the other has not stored yet.
func TestArtists_oneChangeAtATime(t *testing.T) {
	ctx := t.Context()
	db := openStore(t)
	song, err := db.CreateSong(ctx, "Die Pendler")
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan studio.ArtistRequest)
	release := make(chan struct{})
	w := &fakeWriter{fn: func(_ context.Context, req studio.ArtistRequest) (store.Artist, error) {
		entered <- req
		<-release
		a := req.Artist
		a.Proven += req.Text + ";"
		return a, nil
	}}
	artists := NewArtists(db, w, nil)

	errs := make(chan error, 2)
	go func() { errs <- artists.Change(ctx, song.ArtistID, "eins") }()
	waittest.Recv(t, "the first change to reach the writer", entered)
	go func() { errs <- artists.Change(ctx, song.ArtistID, "zwei") }()

	// A change that cannot get its turn gives up with its context, without waiting for the one before it.
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if err := artists.Change(gone, song.ArtistID, "drei"); !errors.Is(err, context.Canceled) {
		t.Errorf("err %v, want context.Canceled", err)
	}

	release <- struct{}{}
	if err := waittest.Recv(t, "the first change", errs); err != nil {
		t.Fatal(err)
	}
	// Only now does the second read the profile: it finds what the first stored.
	req := waittest.Recv(t, "the second change to reach the writer", entered)
	if req.Artist.Proven != "eins;" {
		t.Errorf("the second change started from %q, want what the first stored", req.Artist.Proven)
	}
	release <- struct{}{}
	if err := waittest.Recv(t, "the second change", errs); err != nil {
		t.Fatal(err)
	}
	got, err := db.Artist(ctx, song.ArtistID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Proven != "eins;zwei;" {
		t.Errorf("proven %q, want both changes", got.Proven)
	}
}
