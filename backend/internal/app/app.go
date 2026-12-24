// Package app is jamsession's HTTP API.
package app

import (
	"log/slog"
	"net/http"

	"github.com/trick77/ship/kit/httpx"
	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/jamsession/backend/internal/store"
)

// App serves the API over a store.
type App struct {
	Store *store.Store
	Log   *slog.Logger
}

// Handler is the API under /api, kit's probes, and static (the embedded UI) for everything else.
func (a *App) Handler(static http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", static)
	httpx.Health(mux, a.Log, httpx.Check{Name: "store", Run: a.Store.Ping})
	mux.HandleFunc("GET /api/songs", a.songs)
	// An unknown API path is JSON too, never the UI's shell.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteError(w, http.StatusNotFound, "not found")
	})
	return mux
}

func (a *App) songs(w http.ResponseWriter, r *http.Request) {
	songs, err := a.Store.Songs(r.Context())
	if err != nil {
		a.Log.ErrorContext(r.Context(), "list songs", logging.Err(err))
		httpx.WriteError(w, http.StatusInternalServerError, "could not read the songs")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, songs)
}
