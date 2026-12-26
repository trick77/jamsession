package app

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

const (
	// uploadTimeout bounds how long a dropped file may take to arrive: a new song's first recording waits for it.
	uploadTimeout = 5 * time.Minute
	// maxFileName bounds a dropped file's name in characters; it is shown on a card and told to the language model.
	maxFileName = 120
	// noFileName is a dropped file without a name.
	noFileName = "Untitled"
)

// upload is a request's body that remembers why reading it failed: the listener reports its own trouble (the disk)
// and the reader's alike.
type upload struct {
	r   io.Reader
	err error
}

func (u *upload) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		u.err = err
	}
	return n, err
}

// tooLarge is the body of a request that announces more than is taken: it fails before a byte is read.
type tooLarge struct{}

func (tooLarge) Read([]byte) (int, error) {
	return 0, &http.MaxBytesError{Limit: workerapi.MaxTuneBytes}
}

// dropTune takes a recording dropped on the song.
func (a *App) dropTune(w http.ResponseWriter, r *http.Request) {
	song, ok := a.song(w, r)
	if !ok {
		return
	}
	// The server itself sets no limit on reading a body. A writer without deadlines (a test's) goes without.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(uploadTimeout))
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()

	body := &upload{r: http.MaxBytesReader(w, r.Body, workerapi.MaxTuneBytes)}
	if r.ContentLength > workerapi.MaxTuneBytes {
		// Refused by the listener and not here, which then no longer expects a file either.
		body.r = tooLarge{}
	}
	id, err := a.Listener.Listen(r.Context(), song.ID, fileNameOf(r.Header.Get(api.HeaderFileName)), body,
		r.Header.Get("Content-Type"))
	var large *http.MaxBytesError
	switch {
	case err == nil:
	case errors.Is(err, api.ErrNotAudio):
		httpx.WriteError(w, http.StatusUnsupportedMediaType, "not an audio file")
		return
	case errors.Is(err, api.ErrDropCancelled):
		httpx.WriteError(w, http.StatusConflict, "the song goes on without the file")
		return
	case errors.As(err, &large):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the file is too large")
		return
	case body.err != nil:
		httpx.WriteError(w, http.StatusBadRequest, "the file did not arrive whole")
		return
	default:
		failed(w, r, err, "could not take the file")
		return
	}
	tune, err := a.Store.Tune(r.Context(), id)
	if err != nil {
		failed(w, r, err, "could not read the tune")
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, tune)
}

// fileNameOf is a dropped file's name from its header: the name alone, without a path or anything that is not to be
// seen, and not longer than a card can hold.
func fileNameOf(header string) string {
	name, err := url.PathUnescape(header)
	if err != nil {
		name = header // sent as it is, by something other than the page
	}
	name = strings.ToValidUTF8(name, "")
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return -1
		}
		return c
	}, name))
	if runes := []rune(name); len(runes) > maxFileName {
		// The end goes on saying what kind of file it is.
		const tail = 10
		name = string(runes[:maxFileName-tail-1]) + "…" + string(runes[len(runes)-tail:])
	}
	if name == "" {
		return noFileName
	}
	return name
}

// moveTune moves the sung line of the song's current tune by whole octaves.
func (a *App) moveTune(w http.ResponseWriter, r *http.Request) {
	var in api.Octaves
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	if in.Octaves < -workerapi.MaxOctaves || in.Octaves > workerapi.MaxOctaves {
		httpx.WriteError(w, http.StatusBadRequest, "octaves is -2 to 2")
		return
	}
	song, ok := a.song(w, r)
	if !ok {
		return
	}
	if song.TuneID == "" {
		httpx.WriteError(w, http.StatusConflict, "the song follows no tune")
		return
	}
	var tune store.Tune
	err := a.Store.SetTuneOctaves(r.Context(), song.ID, song.TuneID, in.Octaves)
	if err == nil {
		tune, err = a.Store.Tune(r.Context(), song.TuneID)
	}
	if err != nil {
		failed(w, r, err, "could not move the tune")
		return
	}
	a.Events.Changed(song.ID)
	httpx.WriteJSON(w, http.StatusOK, tune)
}
