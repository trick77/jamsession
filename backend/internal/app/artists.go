package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

// artistChangeTimeout bounds the rewrite of a profile: one call of the writing model, which can take a minute or
// two on a bad day. Generous, because a rewrite given up on is paid for all the same.
const artistChangeTimeout = 5 * time.Minute

func (a *App) artists(w http.ResponseWriter, r *http.Request) {
	artists, err := a.Store.Artists(r.Context())
	if err != nil {
		httpx.ServerError(w, r, err, "could not read the artists")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, artists)
}

func (a *App) artistPage(w http.ResponseWriter, r *http.Request) {
	page, err := a.Store.ArtistPage(r.Context(), r.PathValue("id"))
	if err != nil {
		failed(w, r, err, "could not read the artist")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (a *App) changeArtist(w http.ResponseWriter, r *http.Request) {
	var in api.ArtistChange
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "text is required")
		return
	}
	// Asked before the model is: an unknown artist costs nothing.
	artist, err := a.Store.Artist(r.Context(), r.PathValue("id"))
	if err != nil {
		failed(w, r, err, "could not read the artist")
		return
	}
	if a.Artists == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "no writing model is set up")
		return
	}
	// On its own clock, not the client's: a page closed while the model writes must not throw away a rewrite
	// that is paid for either way.
	ctx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), artistChangeTimeout)
	defer stop()
	if err := a.Artists.Change(ctx, artist.ID, in.Text); err != nil {
		if errors.Is(err, store.ErrTaken) {
			httpx.WriteError(w, http.StatusConflict, "another artist has that name")
			return
		}
		failed(w, r, err, "could not change the artist")
		return
	}
	// The profile is stored; from here on the change is told even if this request's own clock ran out.
	ctx = context.WithoutCancel(ctx)
	page, err := a.Store.ArtistPage(ctx, artist.ID)
	if err != nil {
		failed(w, r, err, "could not read the artist")
		return
	}
	// Each of their songs shows the name, and the colour while it has no cover.
	for _, song := range page.Songs {
		a.Events.Changed(song.ID)
	}
	httpx.WriteJSON(w, http.StatusOK, page.Artist)
}

func (a *App) sheets(w http.ResponseWriter, r *http.Request) {
	sheets, err := a.Store.SavedSheets(r.Context())
	if err != nil {
		httpx.ServerError(w, r, err, "could not read the sheets")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sheets)
}

func (a *App) saveSheet(w http.ResponseWriter, r *http.Request) {
	var in api.Save
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	sheet, err := a.Store.Sheet(r.Context(), r.PathValue("id"))
	if err == nil {
		err = a.Store.SaveSheet(r.Context(), sheet.ID, in.Saved)
	}
	if err != nil {
		failed(w, r, err, "could not save the sheet")
		return
	}
	// The sheet's card in the thread it was looked up for shows whether it is saved.
	if sheet.SongID != "" {
		a.Events.Changed(sheet.SongID)
	}
	w.WriteHeader(http.StatusNoContent)
}
