package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

var (
	_ api.Painter = (*fakePainter)(nil)
	_ api.Artists = (*fakeArtists)(nil)
)

func TestArtists(t *testing.T) {
	r := newRig(t)
	w := r.do(http.MethodGet, "/api/artists", nil)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty: %d %q, want 200 []", w.Code, w.Body.String())
	}
	b := r.newSong("Die Weichen", "Nachtzug")
	a := r.newSong("Abstellgleis", "Rost")
	r.newSong("", "by nobody")
	got := decode[[]store.Artist](t, r.do(http.MethodGet, "/api/artists", nil))
	if len(got) != 2 || got[0].ID != a.ArtistID || got[0].Name != "Abstellgleis" || got[1].ID != b.ArtistID {
		t.Fatalf("artists %+v, want Abstellgleis and Die Weichen by name", got)
	}
}

func TestArtistPage(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug")
	second := r.newSong("Die Weichen", "Abfahrt")
	other := r.newSong("Abstellgleis", "Rost")
	if err := r.st.SetAlbum(t.Context(), s.ID, "Gleis 7"); err != nil {
		t.Fatal(err)
	}
	w := r.do(http.MethodGet, "/api/artists/"+s.ArtistID, nil)
	r.want(w, http.StatusOK)
	page := decode[store.ArtistPage](t, w)
	if page.Artist.ID != s.ArtistID || page.Artist.Name != "Die Weichen" || len(page.Albums) != 1 ||
		page.Albums[0].Title != "Gleis 7" || len(page.Songs) != 2 {
		t.Fatalf("page %+v", page)
	}
	ids := []string{page.Songs[0].ID, page.Songs[1].ID}
	if !slices.Contains(ids, s.ID) || !slices.Contains(ids, second.ID) || slices.Contains(ids, other.ID) {
		t.Fatalf("songs %v, want the artist's two", ids)
	}
	for _, field := range []string{`"artist"`, `"albums"`, `"songs"`} {
		if !strings.Contains(w.Body.String(), field) {
			t.Errorf("field names: no %s in %s", field, w.Body.String())
		}
	}
	r.want(r.do(http.MethodGet, "/api/artists/nope", nil), http.StatusNotFound)
}

func TestChangeArtist(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug")
	second := r.newSong("Die Weichen", "Abfahrt")
	other := r.newSong("Abstellgleis", "Rost")
	path := "/api/artists/" + s.ArtistID + "/change"

	// The rewrite, as the model would store it.
	r.artists.during = func(ctx context.Context) error {
		a, err := r.st.Artist(ctx, s.ArtistID)
		if err != nil {
			return err
		}
		a.Name, a.Sound, a.Hue = "Die Weichensteller", "rauer, mehr Gitarre", 30
		return r.st.UpdateArtist(ctx, a)
	}
	w := r.do(http.MethodPost, path, api.ArtistChange{Text: " klingt rauer, mehr Gitarre "})
	r.want(w, http.StatusOK)
	got := decode[store.Artist](t, w)
	stored, err := r.st.Artist(t.Context(), s.ArtistID)
	if err != nil {
		t.Fatal(err)
	}
	if got != stored || got.Name != "Die Weichensteller" || got.Sound != "rauer, mehr Gitarre" || got.Hue != 30 {
		t.Fatalf("answered %+v, stored %+v: want the artist as stored after the change", got, stored)
	}
	// The words go on as they were said.
	if calls, want := r.artists.all(), []changed{{s.ArtistID, " klingt rauer, mehr Gitarre "}}; !slices.Equal(calls, want) {
		t.Fatalf("changes %+v, want %+v", calls, want)
	}
	// Every page of a song of theirs shows the name, and only those.
	if r.hub.count(s.ID) != 1 || r.hub.count(second.ID) != 1 || r.hub.count(other.ID) != 0 {
		t.Fatalf("notifications %d, %d and %d for another's song, want 1, 1, 0",
			r.hub.count(s.ID), r.hub.count(second.ID), r.hub.count(other.ID))
	}

	r.artists.during = nil
	for name, tc := range map[string]struct {
		path string
		in   any
		want int
	}{
		"nothing":        {path, api.ArtistChange{}, http.StatusBadRequest},
		"blank":          {path, api.ArtistChange{Text: " \n\t"}, http.StatusBadRequest},
		"not json":       {path, "text=rauer", http.StatusBadRequest},
		"no body":        {path, "", http.StatusBadRequest},
		"unknown artist": {"/api/artists/nope/change", api.ArtistChange{Text: "rauer"}, http.StatusNotFound},
		// Blank words are refused before anything is looked up.
		"unknown and blank": {"/api/artists/nope/change", api.ArtistChange{}, http.StatusBadRequest},
	} {
		if w := r.do(http.MethodPost, tc.path, tc.in); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.want)
		}
	}
	if n := len(r.artists.all()); n != 1 {
		t.Fatalf("%d changes after refused requests, want 1: the model is not asked for nothing", n)
	}
	r.want(r.do(http.MethodPost, path, api.ArtistChange{Text: strings.Repeat("x", maxBody)}), http.StatusRequestEntityTooLarge)

	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"name taken":      {fmt.Errorf("store the profile: %w", store.ErrTaken), http.StatusConflict},
		"gone meanwhile":  {fmt.Errorf("read the artist: %w", store.ErrNotFound), http.StatusNotFound},
		"model failed":    {errors.New("the model's key is missing"), http.StatusInternalServerError},
		"model timed out": {context.DeadlineExceeded, http.StatusInternalServerError},
	} {
		r.artists.err = tc.err
		w := r.do(http.MethodPost, path, api.ArtistChange{Text: "heisst jetzt Abstellgleis"})
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.want)
			continue
		}
		r.want(w, tc.want)
		if strings.Contains(w.Body.String(), "key") {
			t.Errorf("%s: body leaks the cause: %s", name, w.Body.String())
		}
	}
	// A change that failed changed nothing a page shows.
	if r.hub.count(s.ID) != 1 || r.hub.count(second.ID) != 1 {
		t.Fatalf("failed changes notified: %d and %d, want 1 and 1", r.hub.count(s.ID), r.hub.count(second.ID))
	}

	// An artist without songs changes too; nobody is told.
	if err := r.st.SetArtist(t.Context(), other.ID, ""); err != nil {
		t.Fatal(err)
	}
	r.artists.err = nil
	r.want(r.do(http.MethodPost, "/api/artists/"+other.ArtistID+"/change", api.ArtistChange{Text: "leiser"}), http.StatusOK)
	if r.hub.count(other.ID) != 0 {
		t.Fatalf("a song that left the artist was notified %d times", r.hub.count(other.ID))
	}
}

func TestChangeArtist_OutlivesTheClient(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug")

	// The client leaves while the model writes: the rewrite goes on, on a clock of its own, and is stored.
	clientCtx, leave := context.WithCancel(t.Context())
	defer leave()
	var deadline time.Time
	var bounded bool
	r.artists.during = func(ctx context.Context) error {
		deadline, bounded = ctx.Deadline()
		leave()
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("the change ended with its client: %w", err)
		}
		a, err := r.st.Artist(ctx, s.ArtistID)
		if err != nil {
			return err
		}
		a.Voice = "in der ersten Person"
		return r.st.UpdateArtist(ctx, a)
	}
	req := httptest.NewRequestWithContext(clientCtx, http.MethodPost, "/api/artists/"+s.ArtistID+"/change",
		strings.NewReader(`{"text":"singt in der ersten Person"}`))
	w := httptest.NewRecorder()
	started := time.Now()
	r.h.ServeHTTP(w, req)
	r.want(w, http.StatusOK)
	if clientCtx.Err() == nil {
		t.Fatal("the client never left: nothing was tested")
	}
	if got := decode[store.Artist](t, w); got.Voice != "in der ersten Person" {
		t.Fatalf("answered %+v, want the rewritten profile", got)
	}
	// The song's page is told although the one who asked is gone: another page may be open.
	if r.hub.count(s.ID) != 1 {
		t.Fatalf("notifications %d, want 1", r.hub.count(s.ID))
	}
	// Bounded all the same, by the change's own limit.
	if !bounded {
		t.Fatal("the change has no deadline: a model that hangs would hold the request for good")
	}
	if left := deadline.Sub(started); left < artistChangeTimeout {
		t.Fatalf("deadline %v after the request began, want the change's own %v", left, artistChangeTimeout)
	}
}

func TestChangeArtist_NoWriter(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug")
	r.app.Artists = nil
	path := "/api/artists/" + s.ArtistID + "/change"
	r.want(r.do(http.MethodPost, path, api.ArtistChange{Text: "rauer"}), http.StatusServiceUnavailable)
	// What is wrong with the request itself is still said first.
	r.want(r.do(http.MethodPost, path, api.ArtistChange{}), http.StatusBadRequest)
	r.want(r.do(http.MethodPost, "/api/artists/nope/change", api.ArtistChange{Text: "rauer"}), http.StatusNotFound)
	if r.hub.count(s.ID) != 0 {
		t.Fatalf("a refused change notified %d times", r.hub.count(s.ID))
	}
	// Reading needs no writer.
	r.want(r.do(http.MethodGet, "/api/artists/"+s.ArtistID, nil), http.StatusOK)
}

func TestSheets(t *testing.T) {
	r := newRig(t)
	w := r.do(http.MethodGet, "/api/sheets", nil)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty: %d %q, want 200 []", w.Code, w.Body.String())
	}
	s := r.newSong("A", "T")
	sheet, err := r.st.AddSheet(t.Context(), store.Sheet{SongID: s.ID, Name: "Nachtzug nach Chur", Summary: "warm",
		Traits: "warm folk", Sources: []store.Source{{Title: "Wiki", URL: "https://example.org/nachtzug"}}})
	if err != nil {
		t.Fatal(err)
	}
	// Looked up for no song.
	loose, err := r.st.AddSheet(t.Context(), store.Sheet{Name: "Schrammelmusik"})
	if err != nil {
		t.Fatal(err)
	}
	// Every reference is listed; the pinned ones on their own.
	if got := decode[[]store.Sheet](t, r.do(http.MethodGet, "/api/sheets", nil)); len(got) != 2 || got[0].ID != loose.ID {
		t.Fatalf("sheets %+v, want both, the one used last first", got)
	}
	if got := decode[[]store.Sheet](t, r.do(http.MethodGet, "/api/sheets?pinned=1", nil)); len(got) != 0 {
		t.Fatalf("sheets %+v, want none pinned", got)
	}

	path := "/api/sheets/" + sheet.ID + "/save"
	w = r.do(http.MethodPost, path, api.Save{Saved: true})
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("status %d body %q, want a bare 204", w.Code, w.Body.String())
	}
	got := decode[[]store.Sheet](t, r.do(http.MethodGet, "/api/sheets?pinned=1", nil))
	if len(got) != 1 || got[0].ID != sheet.ID || !got[0].Saved || got[0].Name != "Nachtzug nach Chur" ||
		len(got[0].Sources) != 1 || got[0].Sources[0].URL != "https://example.org/nachtzug" {
		t.Fatalf("sheets %+v, want the saved one", got)
	}
	// The card in the song's thread shows that it is saved.
	if r.hub.count(s.ID) != 1 {
		t.Fatalf("notifications %d, want 1", r.hub.count(s.ID))
	}

	// A sheet of no song has no page to tell.
	r.want(r.do(http.MethodPost, "/api/sheets/"+loose.ID+"/save", api.Save{Saved: true}), http.StatusNoContent)
	if got := decode[[]store.Sheet](t, r.do(http.MethodGet, "/api/sheets?pinned=1", nil)); len(got) != 2 {
		t.Fatalf("%d sheets, want both saved", len(got))
	}

	// Let go again.
	r.want(r.do(http.MethodPost, path, api.Save{}), http.StatusNoContent)
	got = decode[[]store.Sheet](t, r.do(http.MethodGet, "/api/sheets?pinned=1", nil))
	if len(got) != 1 || got[0].ID != loose.ID {
		t.Fatalf("sheets %+v, want only the one still saved", got)
	}
	if r.hub.count(s.ID) != 2 {
		t.Fatalf("notifications %d, want 2", r.hub.count(s.ID))
	}

	for name, tc := range map[string]struct {
		path string
		in   any
		want int
	}{
		"unknown":  {"/api/sheets/nope/save", api.Save{Saved: true}, http.StatusNotFound},
		"not json": {path, "saved=true", http.StatusBadRequest},
		"no body":  {path, "", http.StatusBadRequest},
	} {
		if w := r.do(http.MethodPost, tc.path, tc.in); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.want)
		}
	}
	if r.hub.count(s.ID) != 2 {
		t.Fatalf("refused requests notified: %d, want 2", r.hub.count(s.ID))
	}

	// A saved sheet outlives the song it was looked up for, and can still be let go.
	r.want(r.do(http.MethodPost, path, api.Save{Saved: true}), http.StatusNoContent)
	r.want(r.do(http.MethodDelete, "/api/songs/"+s.ID, nil), http.StatusNoContent)
	if got := decode[[]store.Sheet](t, r.do(http.MethodGet, "/api/sheets?pinned=1", nil)); len(got) != 2 {
		t.Fatalf("%d sheets after their song went, want 2", len(got))
	}
	r.want(r.do(http.MethodPost, path, api.Save{}), http.StatusNoContent)
}
