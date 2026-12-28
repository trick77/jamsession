package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// fakeListener reads the file and stores its tune; nobody listens to it.
type fakeListener struct {
	st  *store.Store
	log *callLog

	mu  sync.Mutex
	err error
	// name, mime and body are those of the last file.
	name, mime, body string
	expected         []string
}

func (f *fakeListener) Listen(ctx context.Context, songID, name string, file io.Reader, mime string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	f.name, f.mime, f.body = name, mime, string(raw)
	id := store.NewID()
	_, err = f.st.AddTune(ctx, store.Tune{ID: id, SongID: songID, Name: name, File: api.TuneName(id, "mp3")})
	return id, err
}

func (f *fakeListener) Cancel(_ context.Context, songID, tuneID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log.add(strings.TrimSpace("tune " + songID + " " + tuneID))
	return f.err
}

func (f *fakeListener) Expect(songID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expected = append(f.expected, songID)
}

func (f *fakeListener) Expected(string) bool { return false }

func (f *fakeListener) Await(context.Context, string) error { return nil }

// readyTune is a tune of the song that was listened to and is its current one.
func (r *rig) readyTune(songID string) store.Tune {
	r.t.Helper()
	ctx := r.t.Context()
	tune, err := r.st.AddTune(ctx, store.Tune{SongID: songID, Name: "a.mp3", File: "tunes/a.mp3"})
	if err != nil {
		r.t.Fatal(err)
	}
	tune.Score, tune.Seconds = "X:1", 200
	if err := r.st.FinishTune(ctx, tune); err != nil {
		r.t.Fatal(err)
	}
	if tune, err = r.st.Tune(ctx, tune.ID); err != nil {
		r.t.Fatal(err)
	}
	return tune
}

func TestDropTune(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	path := "/api/songs/" + s.ID + "/tune"

	w := r.do(http.MethodPost, path, "the bytes", api.HeaderFileName, "Z%C3%BCri%20West.mp3", "Content-Type", "audio/mpeg")
	r.want(w, http.StatusAccepted)
	got := decode[store.Tune](t, w)
	if got.ID == "" || got.SongID != s.ID || got.Name != "Züri West.mp3" || got.Status != store.TuneListening || got.HasScore {
		t.Fatalf("answered %+v", got)
	}
	if r.tunes.body != "the bytes" || r.tunes.mime != "audio/mpeg" {
		t.Errorf("handed on %q as %q", r.tunes.body, r.tunes.mime)
	}
	if strings.Contains(w.Body.String(), "tunes/") {
		t.Errorf("the answer names the file: %s", w.Body.String())
	}

	r.want(r.do(http.MethodPost, "/api/songs/nope/tune", "x"), http.StatusNotFound)
	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"not audio":        {api.ErrNotAudio, http.StatusUnsupportedMediaType},
		"given up on":      {api.ErrDropCancelled, http.StatusConflict},
		"song gone":        {store.ErrNotFound, http.StatusNotFound},
		"the disk is full": {errors.New("no space left"), http.StatusInternalServerError},
	} {
		r.tunes.err = tc.err
		if w := r.do(http.MethodPost, path, "x"); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.want)
		}
	}
	r.tunes.err = nil

	send := func(body io.Reader, size int64) int {
		req := httptest.NewRequest(http.MethodPost, path, body)
		req.ContentLength = size
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		return w.Code
	}
	// Refused by what it announces, before anything is read.
	if got := send(strings.NewReader("x"), workerapi.MaxTuneBytes+1); got != http.StatusRequestEntityTooLarge {
		t.Errorf("announced too large: status %d, want 413", got)
	}
	if got := send(brokenOff{}, -1); got != http.StatusBadRequest {
		t.Errorf("broken off: status %d, want 400", got)
	}
}

// brokenOff is a body whose sender went away.
type brokenOff struct{}

func (brokenOff) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestFileNameOf(t *testing.T) {
	long := strings.Repeat("ä", 200) + ".flac"
	for in, want := range map[string]string{
		"":                         noFileName,
		"song.mp3":                 "song.mp3",
		"100%.mp3":                 "100%.mp3",
		"a%2Fb%5Cc.mp3":            "c.mp3",
		"%20a%00%0Ab%E2%80%AE.wav": "ab.wav",
		"dir/":                     noFileName,
		"%FFx.mp3":                 "x.mp3",
	} {
		if got := fileNameOf(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := fileNameOf(long); len([]rune(got)) != maxFileName || !strings.HasSuffix(got, "ä.flac") {
		t.Errorf("a long name: %q", got)
	}
}

func TestMoveTune(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	path := "/api/songs/" + s.ID + "/tune/octaves"
	r.want(r.do(http.MethodPost, path, api.Octaves{Octaves: 1}), http.StatusConflict)

	tune := r.readyTune(s.ID)
	for i, octaves := range []int{-2, 2, 0} {
		w := r.do(http.MethodPost, path, api.Octaves{Octaves: octaves})
		r.want(w, http.StatusOK)
		if got := decode[store.Tune](t, w); got.ID != tune.ID || got.Octaves != octaves || !got.HasScore {
			t.Errorf("octaves %d: answered %+v", octaves, got)
		}
		if r.hub.count(s.ID) != i+1 {
			t.Errorf("notifications %d, want %d", r.hub.count(s.ID), i+1)
		}
	}
	for name, body := range map[string]any{"too high": api.Octaves{Octaves: 3}, "too low": api.Octaves{Octaves: -3}, "not json": "up"} {
		if w := r.do(http.MethodPost, path, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, w.Code)
		}
	}
	r.want(r.do(http.MethodPost, "/api/songs/nope/tune/octaves", api.Octaves{}), http.StatusNotFound)
}

func TestUse_Tune(t *testing.T) {
	r := newRig(t)
	s, other := r.newSong("A", "T"), r.newSong("B", "U")
	path := "/api/songs/" + s.ID + "/use"
	tune, foreign := r.readyTune(s.ID), r.readyTune(other.ID)

	w := r.do(http.MethodPost, path, api.Use{NoTune: true})
	r.want(w, http.StatusOK)
	if got := decode[store.Song](t, w); got.TuneID != "" {
		t.Errorf("taken off, the song still has %q", got.TuneID)
	}
	w = r.do(http.MethodPost, path, api.Use{TuneID: tune.ID})
	r.want(w, http.StatusOK)
	if got := decode[store.Song](t, w); got.TuneID != tune.ID {
		t.Errorf("put back, the song has %q", got.TuneID)
	}
	r.want(r.do(http.MethodPost, path, api.Use{TuneID: foreign.ID}), http.StatusNotFound)
	r.want(r.do(http.MethodPost, path, api.Use{TuneID: tune.ID, NoTune: true}), http.StatusBadRequest)
	r.want(r.do(http.MethodPost, path, api.Use{NoTune: true, Title: "x"}), http.StatusBadRequest)
}

func TestCancel_Tune(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	path := "/api/songs/" + s.ID + "/cancel"
	r.want(r.do(http.MethodPost, path, api.Cancel{What: api.CancelTune}), http.StatusNoContent)
	r.want(r.do(http.MethodPost, path, api.Cancel{What: api.CancelTune, TuneID: "tu1"}), http.StatusNoContent)
	r.want(r.do(http.MethodPost, path, api.Cancel{What: api.CancelRecording, TuneID: "tu1"}), http.StatusBadRequest)
	if got, want := r.cancels.all(), []string{"tune " + s.ID, "tune " + s.ID + " tu1"}; !slices.Equal(got, want) {
		t.Fatalf("cancelled %v, want %v: all of them, then the one named, and the recordings go on", got, want)
	}
	r.want(r.do(http.MethodPost, "/api/songs/nope/cancel", api.Cancel{What: api.CancelTune}), http.StatusNotFound)
	r.tunes.err = errors.New("database is locked")
	r.want(r.do(http.MethodPost, path, api.Cancel{What: api.CancelTune}), http.StatusInternalServerError)
}

func TestNewSong_Tune(t *testing.T) {
	r := newRig(t)
	w := r.do(http.MethodPost, "/api/songs", api.NewSong{Text: "auf diese Melodie", Tune: true})
	r.want(w, http.StatusCreated)
	id := decode[store.Song](t, w).ID
	r.want(r.do(http.MethodPost, "/api/songs", api.NewSong{Text: "ohne"}), http.StatusCreated)
	if !slices.Equal(r.tunes.expected, []string{id}) {
		t.Fatalf("files expected for %v, want only %s", r.tunes.expected, id)
	}
	// A song that did not come to be waits for no file.
	r.talker.err = errors.New("no model")
	r.want(r.do(http.MethodPost, "/api/songs", api.NewSong{Text: "x", Tune: true}), http.StatusInternalServerError)
	if got, want := r.cancels.all(), []string{"tune " + r.tunes.expected[1]}; !slices.Equal(got, want) {
		t.Fatalf("cancelled %v, want %v", got, want)
	}
}

func TestDeleteSong_TuneFiles(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	tune, err := r.st.AddTune(t.Context(), store.Tune{SongID: s.ID, Name: "a.mp3", File: "tunes/late.mp3"})
	if err != nil {
		t.Fatal(err)
	}
	r.write(tune.File, "audio")
	r.want(r.do(http.MethodDelete, "/api/songs/"+s.ID, nil), http.StatusNoContent)
	r.gone(tune.File)
}
