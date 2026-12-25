package app

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

// fakeReferences reads a reference up by marking it known in the store, or fails with err.
type fakeReferences struct {
	mu    sync.Mutex
	st    *store.Store
	err   error
	asked []string
}

func (f *fakeReferences) ReadUp(ctx context.Context, id string) (store.Sheet, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, id)
	if f.err != nil {
		return store.Sheet{}, f.err
	}
	sh, err := f.st.Sheet(ctx, id)
	if err != nil {
		return store.Sheet{}, err
	}
	sh.Summary, sh.Known, sh.Sources = "Read up.", true, []store.Source{{Title: "Wiki", URL: "https://example.org/w"}}
	if err := f.st.RewriteSheet(ctx, sh); err != nil {
		return store.Sheet{}, err
	}
	return f.st.Sheet(ctx, id)
}

func TestSheet_readUp(t *testing.T) {
	r := newRig(t)
	refs := &fakeReferences{st: r.st}
	r.app.References = refs
	s := r.newSong("A", "T")
	sheet, err := r.st.AddSheet(t.Context(), store.Sheet{SongID: s.ID, Kind: store.SheetArtist, Name: "Die Gleisarbeiter", Summary: "Vague.", Traits: "rock"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/sheets/" + sheet.ID + "/readup"

	got := decode[store.Sheet](t, r.do(http.MethodPost, path, nil))
	if got.ID != sheet.ID || got.Summary != "Read up." || !got.Known || len(got.Sources) != 1 {
		t.Fatalf("read up: %+v", got)
	}
	// The card in the thread it was looked up for shows what was read.
	if r.hub.count(s.ID) != 1 {
		t.Fatalf("notifications %d, want 1", r.hub.count(s.ID))
	}

	for name, tc := range map[string]struct {
		path string
		err  error
		want int
	}{
		"unknown":       {"/api/sheets/nope/readup", nil, http.StatusNotFound},
		"no search":     {path, api.ErrNoSearch, http.StatusConflict},
		"nothing found": {path, api.ErrNothingFound, http.StatusUnprocessableEntity},
		"it fails":      {path, errors.New("upstream down"), http.StatusInternalServerError},
	} {
		refs.err = tc.err
		if w := r.do(http.MethodPost, tc.path, nil); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.want)
		}
	}
	if r.hub.count(s.ID) != 1 {
		t.Errorf("refused requests notified: %d, want 1", r.hub.count(s.ID))
	}

	// An app without a conversation cannot read up; it says so and asks nobody.
	asked := len(refs.asked)
	r.app.References = nil
	r.h = r.app.Handler(http.NotFoundHandler())
	r.want(r.do(http.MethodPost, path, nil), http.StatusConflict)
	if len(refs.asked) != asked {
		t.Errorf("asked %d times, want %d", len(refs.asked), asked)
	}
}

func TestSheet_delete(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	sheet, err := r.st.AddSheet(t.Context(), store.Sheet{SongID: s.ID, Name: "Die Gleisarbeiter", Summary: "s", Traits: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.AddItem(t.Context(), store.Item{SongID: s.ID, Kind: store.ItemSheet, Ref: sheet.ID}); err != nil {
		t.Fatal(err)
	}
	w := r.do(http.MethodDelete, "/api/sheets/"+sheet.ID, nil)
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("status %d body %q, want a bare 204", w.Code, w.Body.String())
	}
	if got := decode[[]store.Sheet](t, r.do(http.MethodGet, "/api/sheets", nil)); len(got) != 0 {
		t.Fatalf("sheets %+v, want none", got)
	}
	// Its card leaves the thread it was looked up for.
	if th := decode[store.Thread](t, r.do(http.MethodGet, "/api/songs/"+s.ID, nil)); len(th.Sheets) != 0 || len(th.Items) != 0 {
		t.Errorf("thread after the delete: %+v, %+v", th.Sheets, th.Items)
	}
	if r.hub.count(s.ID) != 1 {
		t.Errorf("notifications %d, want 1", r.hub.count(s.ID))
	}
	r.want(r.do(http.MethodDelete, "/api/sheets/"+sheet.ID, nil), http.StatusNotFound)
	if r.hub.count(s.ID) != 1 {
		t.Errorf("a refused delete notified: %d, want 1", r.hub.count(s.ID))
	}
}
