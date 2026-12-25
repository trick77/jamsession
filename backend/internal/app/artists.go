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
	list := a.Store.Sheets
	if r.URL.Query().Get("pinned") == "1" {
		list = a.Store.SavedSheets
	}
	sheets, err := list(r.Context())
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
	a.sheetChanged(sheet)
	w.WriteHeader(http.StatusNoContent)
}

// sheetChanged tells the thread the reference was first looked up for, whose card shows it. Other threads that
// show it read it again when they are opened.
func (a *App) sheetChanged(sheet store.Sheet) {
	if sheet.SongID != "" {
		a.Events.Changed(sheet.SongID)
	}
}

func (a *App) readUpSheet(w http.ResponseWriter, r *http.Request) {
	if a.References == nil {
		httpx.WriteError(w, http.StatusConflict, api.ErrNoSearch.Error())
		return
	}
	sheet, err := a.References.ReadUp(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, api.ErrNoSearch):
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, api.ErrNothingFound):
		httpx.WriteError(w, http.StatusUnprocessableEntity, err.Error())
		return
	case err != nil:
		failed(w, r, err, "could not read the reference up")
		return
	}
	a.sheetChanged(sheet)
	httpx.WriteJSON(w, http.StatusOK, sheet)
}

func (a *App) deleteSheet(w http.ResponseWriter, r *http.Request) {
	sheet, err := a.Store.Sheet(r.Context(), r.PathValue("id"))
	if err == nil {
		err = a.Store.DeleteSheet(r.Context(), sheet.ID)
	}
	if err != nil {
		failed(w, r, err, "could not delete the reference")
		return
	}
	a.sheetChanged(sheet)
	w.WriteHeader(http.StatusNoContent)
}
