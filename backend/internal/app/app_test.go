package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/events"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/tags"
)

var (
	_ Store  = (*store.Store)(nil)
	_ Events = (*events.Hub)(nil)
	_ Tagger = tags.Write
)

// said is one Say call.
type said struct {
	song string
	msg  api.Message
}

// callLog is the order in which the fakes were asked to cancel.
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (c *callLog) add(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, call)
}

func (c *callLog) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

// fakeTalker takes messages and answers nothing.
type fakeTalker struct {
	mu      sync.Mutex
	err     error
	said    []said
	cancels []string
	// answering are the songs an answer is being written for.
	answering map[string]bool
	log       *callLog
}

func (f *fakeTalker) Answering(songID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.answering[songID]
}

func (f *fakeTalker) Say(_ context.Context, songID string, msg api.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.said = append(f.said, said{songID, msg})
	return nil
}

func (f *fakeTalker) Cancel(songID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels = append(f.cancels, songID)
	f.log.add("answer " + songID)
}

type fakeRecorder struct {
	mu      sync.Mutex
	err     error
	cancels []string
	status  api.Status
	log     *callLog
}

func (f *fakeRecorder) Record(context.Context, string, string, string, int) (string, error) {
	return "", errors.New("not used by the HTTP layer")
}

// A retake goes through the conversation, never through a route.
func (f *fakeRecorder) Retake(context.Context, string, string, float64, int) (string, error) {
	return "", errors.New("not used by the HTTP layer")
}

func (f *fakeRecorder) Cancel(_ context.Context, songID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels = append(f.cancels, songID)
	f.log.add("recording " + songID)
	return f.err
}

func (f *fakeRecorder) Status(context.Context) api.Status { return f.status }

type fakePainter struct {
	mu  sync.Mutex
	err error
	log *callLog
}

func (f *fakePainter) Paint(context.Context, string, api.CoverRequest) (string, error) {
	return "", errors.New("not used by the HTTP layer")
}

func (f *fakePainter) Cancel(_ context.Context, songID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log.add("cover " + songID)
	return f.err
}

// changed is one Change call.
type changed struct {
	artist, text string
}

// fakeArtists takes changes; what a change does to the profile is the test's to say.
type fakeArtists struct {
	mu      sync.Mutex
	err     error
	changes []changed
	// during runs inside Change with its context, as the model's call would.
	during func(ctx context.Context) error
}

func (f *fakeArtists) Change(ctx context.Context, artistID, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.changes = append(f.changes, changed{artistID, text})
	if f.during != nil {
		if err := f.during(ctx); err != nil {
			return err
		}
	}
	return f.err
}

func (f *fakeArtists) all() []changed {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.changes)
}

// countingHub is the real hub that also counts the notifications per song.
type countingHub struct {
	*events.Hub
	mu sync.Mutex
	n  map[string]int
}

func (c *countingHub) Changed(songID string) {
	c.mu.Lock()
	c.n[songID]++
	c.mu.Unlock()
	c.Hub.Changed(songID)
}

func (c *countingHub) count(songID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[songID]
}

// fakeTagger marks what it copies and keeps the tag it was given.
type fakeTagger struct {
	err error
	got tags.Tags
}

func (f *fakeTagger) write(dst io.Writer, src io.Reader, t tags.Tags) error {
	f.got = t
	if _, err := io.WriteString(dst, "TAGGED:"); err != nil {
		return err
	}
	if f.err != nil {
		// Fails after it began to write, as a tagger that chokes on the audio would.
		return f.err
	}
	_, err := io.Copy(dst, src)
	return err
}

type rig struct {
	t      *testing.T
	st     *store.Store
	talker *fakeTalker
	rec    *fakeRecorder
	tunes  *fakeListener
	// painter and artists are the app's; a test takes one away through app.
	painter *fakePainter
	artists *fakeArtists
	// cancels is what the talker, the recorder and the painter were asked to stop, in order.
	cancels *callLog
	hub     *countingHub
	tagger  *fakeTagger
	dataDir string
	app     *App
	h       http.Handler
}

func newRig(t *testing.T) *rig {
	t.Helper()
	// Below the temp directory, so a test can put a file beside the data directory.
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	log := &callLog{}
	r := &rig{t: t, st: st, talker: &fakeTalker{answering: map[string]bool{}, log: log}, rec: &fakeRecorder{log: log},
		painter: &fakePainter{log: log}, artists: &fakeArtists{},
		tunes:  &fakeListener{st: st, log: log},
		tagger: &fakeTagger{}, dataDir: dataDir, cancels: log,
		hub: &countingHub{Hub: events.New(), n: map[string]int{}}}
	t.Cleanup(r.hub.Close)
	static := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "shell") })
	r.app = &App{Store: st, Talker: r.talker, Recorder: r.rec, Painter: r.painter, Artists: r.artists, Events: r.hub,
		Ideas: &fakeIdeas{}, Listener: r.tunes,
		DataDir: dataDir, Tag: r.tagger.write, Log: slog.New(slog.DiscardHandler)}
	r.h = r.app.Handler(static)
	return r
}

// do sends a request; a body that is not a string is sent as JSON.
func (r *rig) do(method, path string, body any, header ...string) *httptest.ResponseRecorder {
	r.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			r.t.Fatal(err)
		}
		rd = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, path, rd)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

// want fails unless the response has that status; an error status must carry the JSON error body.
func (r *rig) want(w *httptest.ResponseRecorder, status int) {
	r.t.Helper()
	if w.Code != status {
		r.t.Fatalf("status %d, want %d; body %q", w.Code, status, w.Body.String())
	}
	if status >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error == "" {
			r.t.Fatalf("error body %q, want {\"error\": ...}", w.Body.String())
		}
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v in %q", err, w.Body.String())
	}
	return v
}

// song is a song with lyrics, a style and one recording of two takes; the first take has audio on disk.
type song struct {
	store.Song
	lyrics store.Lyrics
	style  store.Style
	rec    store.Recording
	// audio is the content of the first take's file.
	audio string
}

func (r *rig) newSong(artist, title string) song {
	r.t.Helper()
	ctx := r.t.Context()
	s, err := r.st.CreateSong(ctx, artist)
	if err != nil {
		r.t.Fatal(err)
	}
	if title != "" {
		if err := r.st.SetTitle(ctx, s.ID, title); err != nil {
			r.t.Fatal(err)
		}
	}
	out := song{audio: "0123456789"}
	if out.lyrics, err = r.st.AddLyrics(ctx, s.ID, "[verse]\nDer Zug rollt an\nund keiner steigt aus\n\n[chorus]\nNachtzug", "de"); err != nil {
		r.t.Fatal(err)
	}
	if out.style, err = r.st.AddStyle(ctx, store.Style{SongID: s.ID, Summary: "warm", Caption: "warm folk"}); err != nil {
		r.t.Fatal(err)
	}
	if out.rec, err = r.st.AddRecording(ctx, s.ID, out.lyrics.ID, out.style.ID, []int64{1, 2}); err != nil {
		r.t.Fatal(err)
	}
	r.setAudio(out.rec.Takes[0], "audio/"+out.rec.Takes[0].ID+".mp3")
	r.write("audio/"+out.rec.Takes[0].ID+".mp3", out.audio)
	if out.Song, err = r.st.Song(ctx, s.ID); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// setAudio stores name as the take's audio file.
func (r *rig) setAudio(take store.Take, name string) {
	r.t.Helper()
	take.Status, take.Audio = store.TakeDone, name
	if err := r.st.UpdateTake(r.t.Context(), take); err != nil {
		r.t.Fatal(err)
	}
}

// write puts a file below the data directory (or, with "..", beside it).
func (r *rig) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.dataDir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// newCover adds a cover to the song; with an extension it is done and its picture is on disk under the name the
// painter gives it, without one it is still queued.
func (r *rig) newCover(songID, ext, picture string) store.Cover {
	r.t.Helper()
	c, err := r.st.AddCover(r.t.Context(), store.Cover{SongID: songID, Summary: "ein Zug bei Nacht", Prompt: "a night train"})
	if err != nil {
		r.t.Fatal(err)
	}
	if ext == "" {
		return c
	}
	r.write(api.CoverName(c.ID, ext), picture)
	return r.setPicture(c, api.CoverName(c.ID, ext))
}

// setPicture stores name as the cover's file.
func (r *rig) setPicture(c store.Cover, name string) store.Cover {
	r.t.Helper()
	c.Status, c.File, c.Hue = store.CoverDone, name, 200
	if err := r.st.UpdateCover(r.t.Context(), c); err != nil {
		r.t.Fatal(err)
	}
	c, err := r.st.Cover(r.t.Context(), c.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

// gone fails unless no file of that name is below the data directory.
func (r *rig) gone(name string) {
	r.t.Helper()
	if _, err := os.Stat(filepath.Join(r.dataDir, filepath.FromSlash(name))); !errors.Is(err, os.ErrNotExist) {
		r.t.Fatalf("%s: %v, want gone", name, err)
	}
}

func (r *rig) stored(id string) store.Song {
	r.t.Helper()
	s, err := r.st.Song(r.t.Context(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func TestSongs(t *testing.T) {
	r := newRig(t)
	w := r.do(http.MethodGet, "/api/songs", nil)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty: %d %q, want 200 []", w.Code, w.Body.String())
	}
	want, err := r.st.CreateSong(t.Context(), "Nachtzug")
	if err != nil {
		t.Fatal(err)
	}
	w = r.do(http.MethodGet, "/api/songs", nil)
	got := decode[[]store.Song](t, w)
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	if !strings.Contains(w.Body.String(), `"createdAt"`) {
		t.Errorf("field names: %s", w.Body.String())
	}
}

func TestStoreDown(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	cover := r.newCover(s.ID, "jpg", "picture")
	sheet, err := r.st.AddSheet(t.Context(), store.Sheet{SongID: s.ID, Name: "Nachtzug"})
	if err != nil {
		t.Fatal(err)
	}
	_ = r.st.Close()
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/songs/" + s.ID + "/use", api.Use{CoverID: cover.ID}},
		{http.MethodPost, "/api/songs/" + s.ID + "/cancel", api.Cancel{What: api.CancelCover}},
		{http.MethodGet, "/api/covers/" + cover.ID + "/image", nil},
		{http.MethodGet, "/api/artists", nil},
		{http.MethodGet, "/api/artists/" + s.ArtistID, nil},
		{http.MethodPost, "/api/artists/" + s.ArtistID + "/change", api.ArtistChange{Text: "rauer"}},
		{http.MethodGet, "/api/sheets", nil},
		{http.MethodPost, "/api/sheets/" + sheet.ID + "/save", api.Save{Saved: true}},
		{http.MethodGet, "/api/songs", nil},
		{http.MethodPost, "/api/songs", api.NewSong{Text: "hi"}},
		{http.MethodGet, "/api/songs/" + s.ID, nil},
		{http.MethodDelete, "/api/songs/" + s.ID, nil},
		{http.MethodPost, "/api/songs/" + s.ID + "/messages", api.Message{Text: "hi"}},
		{http.MethodPost, "/api/songs/" + s.ID + "/use", api.Use{Title: "x"}},
		{http.MethodPost, "/api/songs/" + s.ID + "/use", api.Use{NoTune: true}},
		{http.MethodPost, "/api/songs/" + s.ID + "/tune", "audio"},
		{http.MethodPost, "/api/songs/" + s.ID + "/tune/octaves", api.Octaves{Octaves: 1}},
		{http.MethodPost, "/api/songs/" + s.ID + "/cancel", api.Cancel{What: api.CancelTune}},
		{http.MethodPost, "/api/songs/" + s.ID + "/cancel", api.Cancel{What: api.CancelRecording}},
		{http.MethodGet, "/api/songs/" + s.ID + "/events", nil},
		{http.MethodPost, "/api/takes/" + s.rec.Takes[0].ID + "/rating", api.Rating{Rating: 1}},
		{http.MethodGet, "/api/takes/" + s.rec.Takes[0].ID + "/audio", nil},
		{http.MethodGet, "/api/takes/" + s.rec.Takes[0].ID + "/download", nil},
	} {
		w := r.do(tc.method, tc.path, tc.body)
		if w.Code != http.StatusInternalServerError {
			t.Errorf("%s %s: status %d, want 500", tc.method, tc.path, w.Code)
			continue
		}
		r.want(w, http.StatusInternalServerError)
		// The cause goes to the log, not to the caller.
		if body := w.Body.String(); strings.Contains(body, "sql") || strings.Contains(body, "closed") {
			t.Errorf("%s %s: body leaks the cause: %s", tc.method, tc.path, body)
		}
	}
}

func TestRoutes(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/", http.StatusOK},
		{http.MethodGet, "/songs/abc", http.StatusOK},
		{http.MethodGet, "/api/nothing", http.StatusNotFound},
		{http.MethodGet, "/api/", http.StatusNotFound},
		// kit's probes answer this host only; httptest's peer is 192.0.2.1
		{http.MethodGet, "/readyz", http.StatusNotFound},
		// Only the documented methods.
		{http.MethodPut, "/api/songs", http.StatusNotFound},
		{http.MethodPost, "/api/songs/" + s.ID, http.StatusNotFound},
		{http.MethodGet, "/api/songs/" + s.ID + "/messages", http.StatusNotFound},
		{http.MethodGet, "/api/songs/" + s.ID + "/use", http.StatusNotFound},
		{http.MethodGet, "/api/songs/" + s.ID + "/cancel", http.StatusNotFound},
		{http.MethodPost, "/api/songs/" + s.ID + "/events", http.StatusNotFound},
		{http.MethodGet, "/api/takes/" + s.rec.Takes[0].ID + "/rating", http.StatusNotFound},
		{http.MethodPost, "/api/takes/" + s.rec.Takes[0].ID + "/audio", http.StatusNotFound},
		{http.MethodDelete, "/api/takes/" + s.rec.Takes[0].ID + "/download", http.StatusNotFound},
		{http.MethodPost, "/api/status", http.StatusNotFound},
		{http.MethodPost, "/api/covers/x/image", http.StatusNotFound},
		{http.MethodGet, "/api/covers/x", http.StatusNotFound},
		{http.MethodPost, "/api/artists", http.StatusNotFound},
		{http.MethodDelete, "/api/artists/" + s.ArtistID, http.StatusNotFound},
		{http.MethodGet, "/api/artists/" + s.ArtistID + "/change", http.StatusNotFound},
		{http.MethodPost, "/api/sheets", http.StatusNotFound},
		{http.MethodGet, "/api/sheets/x/save", http.StatusNotFound},
	} {
		w := r.do(tc.method, tc.path, nil)
		if w.Code != tc.want {
			t.Errorf("%s %s: status %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
		if strings.HasPrefix(tc.path, "/api/") {
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("%s %s: Content-Type %q, want JSON", tc.method, tc.path, ct)
			}
		}
	}
	if body := r.do(http.MethodGet, "/songs/abc", nil).Body.String(); body != "shell" {
		t.Errorf("app route: %q, want the shell", body)
	}
	for _, path := range []string{"/readyz", "/healthz"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:50000"
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("%s from this host: status %d, want 200", path, w.Code)
		}
	}
}

func TestNewSong(t *testing.T) {
	r := newRig(t)
	w := r.do(http.MethodPost, "/api/songs", api.NewSong{Text: "ein Lied über Nachtzüge", Artist: "Die Weichen"})
	r.want(w, http.StatusCreated)
	got := decode[store.Song](t, w)
	if got.ID == "" || got.Artist != "Die Weichen" {
		t.Fatalf("song %+v", got)
	}
	if got != r.stored(got.ID) {
		t.Fatalf("answered %+v, stored %+v", got, r.stored(got.ID))
	}
	if len(r.talker.said) != 1 || r.talker.said[0].song != got.ID || r.talker.said[0].msg.Text != "ein Lied über Nachtzüge" {
		t.Fatalf("said %+v, want the first message for the new song", r.talker.said)
	}

	for name, body := range map[string]any{
		"no text":    api.NewSong{Artist: "x"},
		"blank text": api.NewSong{Text: "  \n"},
		"not json":   "text=hello",
		"empty body": "",
	} {
		w := r.do(http.MethodPost, "/api/songs", body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, w.Code)
		}
	}
	w = r.do(http.MethodPost, "/api/songs", api.NewSong{Text: strings.Repeat("x", maxBody)})
	r.want(w, http.StatusRequestEntityTooLarge)
	if songs, _ := r.st.Songs(t.Context()); len(songs) != 1 {
		t.Fatalf("%d songs after refused requests, want 1", len(songs))
	}
}

func TestNewSong_MessageNotTaken(t *testing.T) {
	r := newRig(t)
	r.talker.err = errors.New("the model's key is missing")
	w := r.do(http.MethodPost, "/api/songs", api.NewSong{Text: "hallo"})
	r.want(w, http.StatusInternalServerError)
	if strings.Contains(w.Body.String(), "key") {
		t.Errorf("body leaks the cause: %s", w.Body.String())
	}
	if songs, _ := r.st.Songs(t.Context()); len(songs) != 0 {
		t.Fatalf("%d songs left without a first message, want none", len(songs))
	}
}

func TestThread(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "Nachtzug")
	w := r.do(http.MethodGet, "/api/songs/"+s.ID, nil)
	r.want(w, http.StatusOK)
	th := decode[store.Thread](t, w)
	if th.Song.ID != s.ID || th.Song.Title != "Nachtzug" || len(th.Lyrics) != 1 || len(th.Styles) != 1 ||
		len(th.Recordings) != 1 || len(th.Recordings[0].Takes) != 2 || !th.Recordings[0].Takes[0].HasAudio {
		t.Fatalf("thread %+v", th)
	}
	// Where the file lives is nobody's business.
	if strings.Contains(w.Body.String(), ".mp3") {
		t.Errorf("thread names the audio file: %s", w.Body.String())
	}
	if th.Answering || !strings.Contains(w.Body.String(), `"answering":false`) {
		t.Errorf("answering without an answer being written: %s", w.Body.String())
	}

	// An answer in the making shows in the thread of its song alone.
	other := r.newSong("B", "U")
	r.talker.mu.Lock()
	r.talker.answering[s.ID] = true
	r.talker.mu.Unlock()
	if th := decode[store.Thread](t, r.do(http.MethodGet, "/api/songs/"+s.ID, nil)); !th.Answering {
		t.Error("the thread does not say that its answer is being written")
	}
	if th := decode[store.Thread](t, r.do(http.MethodGet, "/api/songs/"+other.ID, nil)); th.Answering {
		t.Error("another song's thread claims an answer")
	}
	r.want(r.do(http.MethodGet, "/api/songs/nope", nil), http.StatusNotFound)
}

func TestDeleteSong(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	other := r.newSong("B", "U")
	file := filepath.Join(r.dataDir, "audio", s.rec.Takes[0].ID+".mp3")
	// A second take whose file is already gone must not stop the delete.
	r.setAudio(s.rec.Takes[1], "audio/missing.mp3")
	// Its own file is there all the same, as after a fetch whose name never reached the row.
	unnamed := "audio/" + s.rec.Takes[1].ID + ".mp3"
	r.write(unnamed, "fetched")

	r.want(r.do(http.MethodDelete, "/api/songs/"+s.ID, nil), http.StatusNoContent)
	if _, err := os.Stat(filepath.Join(r.dataDir, unnamed)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a take's file no row named, after delete: %v, want gone", err)
	}
	if _, err := r.st.Song(t.Context(), s.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("song after delete: %v, want not found", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("audio file after delete: %v, want gone", err)
	}
	if _, err := os.Stat(filepath.Join(r.dataDir, "audio", other.rec.Takes[0].ID+".mp3")); err != nil {
		t.Fatalf("another song's audio: %v", err)
	}
	// The answer first: its turn could still queue a recording after the recordings were stopped.
	// The same for a cover: the turn could still ask for one. The recordings before the tune, whose end lets those
	// that waited for it start.
	if got, want := r.cancels.all(), []string{"answer " + s.ID, "recording " + s.ID, "tune " + s.ID, "cover " + s.ID}; !slices.Equal(got, want) {
		t.Fatalf("cancelled %v, want %v in that order", got, want)
	}
	if r.hub.count(s.ID) != 1 {
		t.Errorf("notifications %d, want 1", r.hub.count(s.ID))
	}
	r.want(r.do(http.MethodDelete, "/api/songs/"+s.ID, nil), http.StatusNotFound)

	// Recordings that cannot be stopped keep the song: deleted under them, their takes would come in for nothing.
	r.rec.err = errors.New("database is locked")
	r.want(r.do(http.MethodDelete, "/api/songs/"+other.ID, nil), http.StatusInternalServerError)
	r.stored(other.ID)
}

func TestDeleteSong_NeverOutsideTheDataDirectory(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	r.write("../precious.mp3", "not ours")
	r.setAudio(s.rec.Takes[1], "../precious.mp3")
	r.want(r.do(http.MethodDelete, "/api/songs/"+s.ID, nil), http.StatusNoContent)
	if _, err := os.Stat(filepath.Join(r.dataDir, "..", "precious.mp3")); err != nil {
		t.Fatalf("a file outside the data directory was removed: %v", err)
	}
}

func TestMessages(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	path := "/api/songs/" + s.ID + "/messages"
	msg := api.Message{Text: "die Zeile ist zu lang", Marks: []api.Mark{
		{Kind: api.MarkLine, Ref: s.lyrics.ID, Line: 2, Label: "Strophe 1, Zeile 2"},
		{Kind: api.MarkMoment, Ref: s.rec.Takes[0].ID, Seconds: 42.5, Label: "0:42"},
	}}
	w := r.do(http.MethodPost, path, msg)
	if w.Code != http.StatusAccepted || w.Body.Len() != 0 {
		t.Fatalf("status %d body %q, want a bare 202", w.Code, w.Body.String())
	}
	// Marks alone say where, not what: refused here, as the conversation would refuse them.
	r.want(r.do(http.MethodPost, path, api.Message{Marks: msg.Marks[:1]}), http.StatusBadRequest)
	if len(r.talker.said) != 1 {
		t.Fatalf("said %d times, want 1", len(r.talker.said))
	}
	got := r.talker.said[0]
	if got.song != s.ID || got.msg.Text != msg.Text || len(got.msg.Marks) != 2 || got.msg.Marks[0] != msg.Marks[0] ||
		got.msg.Marks[1] != msg.Marks[1] {
		t.Fatalf("said %+v, want %+v", got, msg)
	}

	for name, body := range map[string]any{
		"nothing":        api.Message{},
		"blank":          api.Message{Text: "   "},
		"unknown mark":   api.Message{Text: "x", Marks: []api.Mark{{Kind: "word", Ref: "r"}}},
		"mark of no row": api.Message{Text: "x", Marks: []api.Mark{{Kind: api.MarkLine}}},
		"not json":       "{",
	} {
		w := r.do(http.MethodPost, path, body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, w.Code)
		}
	}
	r.want(r.do(http.MethodPost, "/api/songs/nope/messages", msg), http.StatusNotFound)
	if len(r.talker.said) != 1 {
		t.Fatalf("said %d times after refused requests, want 1", len(r.talker.said))
	}

	r.talker.err = errors.New("thread is full")
	r.want(r.do(http.MethodPost, path, msg), http.StatusInternalServerError)
	// The song going away between the check and the message is still "not found".
	r.talker.err = store.ErrNotFound
	r.want(r.do(http.MethodPost, path, msg), http.StatusNotFound)
}

func TestUse(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "")
	other := r.newSong("B", "")
	path := "/api/songs/" + s.ID + "/use"
	cover, foreign := r.newCover(s.ID, "png", "picture"), r.newCover(other.ID, "png", "picture")

	for name, tc := range map[string]struct {
		in   api.Use
		want func(store.Song) bool
	}{
		// The page takes its colour from the cover just chosen.
		"cover":  {api.Use{CoverID: cover.ID}, func(g store.Song) bool { return g.CoverID == cover.ID && g.Hue == cover.Hue }},
		"lyrics": {api.Use{LyricsID: s.lyrics.ID}, func(g store.Song) bool { return g.LyricsID == s.lyrics.ID }},
		"style":  {api.Use{StyleID: s.style.ID}, func(g store.Song) bool { return g.StyleID == s.style.ID }},
		"take":   {api.Use{TakeID: s.rec.Takes[1].ID}, func(g store.Song) bool { return g.TakeID == s.rec.Takes[1].ID }},
		"title":  {api.Use{Title: " Nachtzug "}, func(g store.Song) bool { return g.Title == "Nachtzug" }},
	} {
		before := r.hub.count(s.ID)
		w := r.do(http.MethodPost, path, tc.in)
		r.want(w, http.StatusOK)
		got := decode[store.Song](t, w)
		if !tc.want(got) || got != r.stored(s.ID) {
			t.Errorf("%s: answered %+v, stored %+v", name, got, r.stored(s.ID))
		}
		if r.hub.count(s.ID) != before+1 {
			t.Errorf("%s: notifications %d, want %d", name, r.hub.count(s.ID), before+1)
		}
	}

	before, settled := r.hub.count(s.ID), r.stored(s.ID)
	for name, tc := range map[string]struct {
		path string
		in   any
		want int
	}{
		"nothing":          {path, api.Use{}, http.StatusBadRequest},
		"two":              {path, api.Use{LyricsID: s.lyrics.ID, Title: "x"}, http.StatusBadRequest},
		"blank title":      {path, api.Use{Title: "  "}, http.StatusBadRequest},
		"not json":         {path, "nope", http.StatusBadRequest},
		"unknown lyrics":   {path, api.Use{LyricsID: "nope"}, http.StatusNotFound},
		"another's lyrics": {path, api.Use{LyricsID: other.lyrics.ID}, http.StatusNotFound},
		"another's style":  {path, api.Use{StyleID: other.style.ID}, http.StatusNotFound},
		"another's take":   {path, api.Use{TakeID: other.rec.Takes[0].ID}, http.StatusNotFound},
		"cover and title":  {path, api.Use{CoverID: cover.ID, Title: "x"}, http.StatusBadRequest},
		"cover and take":   {path, api.Use{CoverID: cover.ID, TakeID: s.rec.Takes[0].ID}, http.StatusBadRequest},
		"unknown cover":    {path, api.Use{CoverID: "nope"}, http.StatusNotFound},
		"another's cover":  {path, api.Use{CoverID: foreign.ID}, http.StatusNotFound},
		"unknown song":     {"/api/songs/nope/use", api.Use{Title: "x"}, http.StatusNotFound},
	} {
		if w := r.do(http.MethodPost, tc.path, tc.in); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.want)
		}
	}
	if r.hub.count(s.ID) != before || r.stored(s.ID) != settled {
		t.Fatalf("refused requests changed the song or notified: %+v, %d notifications", r.stored(s.ID), r.hub.count(s.ID)-before)
	}
}

func TestCancel(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	path := "/api/songs/" + s.ID + "/cancel"

	// Each stops only what it names.
	w := r.do(http.MethodPost, path, api.Cancel{What: api.CancelAnswer})
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("status %d body %q, want a bare 204", w.Code, w.Body.String())
	}
	if got, want := r.cancels.all(), []string{"answer " + s.ID}; !slices.Equal(got, want) {
		t.Fatalf("cancelled %v, want %v: the recordings go on", got, want)
	}
	w = r.do(http.MethodPost, path, api.Cancel{What: api.CancelRecording})
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("status %d body %q, want a bare 204", w.Code, w.Body.String())
	}
	settled := []string{"answer " + s.ID, "recording " + s.ID}
	if got := r.cancels.all(); !slices.Equal(got, settled) {
		t.Fatalf("cancelled %v, want %v: the answer goes on", got, settled)
	}

	for name, body := range map[string]any{
		"nothing named": api.Cancel{},
		"unknown":       api.Cancel{What: "everything"},
		"no body":       "",
		"not json":      "what=answer",
	} {
		if w := r.do(http.MethodPost, path, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, w.Code)
		}
	}
	r.want(r.do(http.MethodPost, "/api/songs/nope/cancel", api.Cancel{What: api.CancelAnswer}), http.StatusNotFound)
	r.want(r.do(http.MethodPost, "/api/songs/nope/cancel", api.Cancel{What: api.CancelRecording}), http.StatusNotFound)
	if got := r.cancels.all(); !slices.Equal(got, settled) {
		t.Fatalf("refused requests cancelled something: %v, want %v", got, settled)
	}

	r.rec.err = errors.New("database is locked")
	r.want(r.do(http.MethodPost, path, api.Cancel{What: api.CancelRecording}), http.StatusInternalServerError)
	// The recorder's trouble is not the answer's.
	r.want(r.do(http.MethodPost, path, api.Cancel{What: api.CancelAnswer}), http.StatusNoContent)
}

func TestCancel_Cover(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	path := "/api/songs/" + s.ID + "/cancel"

	w := r.do(http.MethodPost, path, api.Cancel{What: api.CancelCover})
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("status %d body %q, want a bare 204", w.Code, w.Body.String())
	}
	settled := []string{"cover " + s.ID}
	if got := r.cancels.all(); !slices.Equal(got, settled) {
		t.Fatalf("cancelled %v, want %v: the answer and the recordings go on", got, settled)
	}
	r.want(r.do(http.MethodPost, "/api/songs/nope/cancel", api.Cancel{What: api.CancelCover}), http.StatusNotFound)
	if got := r.cancels.all(); !slices.Equal(got, settled) {
		t.Fatalf("an unknown song cancelled something: %v, want %v", got, settled)
	}

	r.painter.err = errors.New("database is locked")
	w = r.do(http.MethodPost, path, api.Cancel{What: api.CancelCover})
	r.want(w, http.StatusInternalServerError)
	if strings.Contains(w.Body.String(), "locked") {
		t.Errorf("body leaks the cause: %s", w.Body.String())
	}
	// The painter's trouble is not the recordings'.
	r.want(r.do(http.MethodPost, path, api.Cancel{What: api.CancelRecording}), http.StatusNoContent)

	// Without a painter no cover is being made: the stop has nothing to do and says so by succeeding, for a song
	// that is there.
	r.app.Painter = nil
	w = r.do(http.MethodPost, path, api.Cancel{What: api.CancelCover})
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("without a painter: status %d body %q, want a bare 204", w.Code, w.Body.String())
	}
	r.want(r.do(http.MethodPost, "/api/songs/nope/cancel", api.Cancel{What: api.CancelCover}), http.StatusNotFound)
}

// stream opens a song's event stream and returns its lines, and what ends it from the client's side.
func (r *rig) stream(songID string) (lines <-chan string, leave func()) {
	r.t.Helper()
	srv := httptest.NewServer(r.h)
	r.t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(waittest.Context(r.t))
	r.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/songs/"+songID+"/events", nil)
	if err != nil {
		r.t.Fatal(err)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = res.Body.Close() })
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		r.t.Fatalf("stream: status %d, Content-Type %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	ch := make(chan string, 64)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			ch <- sc.Text()
		}
	}()
	return ch, cancel
}

// event waits for the next event line of the stream, skipping its other fields and keepalives.
func event(t *testing.T, lines <-chan string) string {
	t.Helper()
	for {
		line := waittest.Recv(t, "an event", lines)
		if name, ok := strings.CutPrefix(line, "event:"); ok {
			return strings.TrimSpace(name)
		}
	}
}

func TestEvents(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	other := r.newSong("B", "U")

	// The headers are back, so the subscription is open: nothing sent from here on is missed.
	lines, leave := r.stream(s.ID)
	r.hub.Changed(s.ID)
	if got := event(t, lines); got != EventChanged {
		t.Fatalf("event %q, want %q", got, EventChanged)
	}
	// Another song's change is not this stream's; the next event is this song's own again, through a real route.
	r.hub.Changed(other.ID)
	r.want(r.do(http.MethodPost, "/api/takes/"+s.rec.Takes[0].ID+"/rating", api.Rating{Rating: 1}), http.StatusNoContent)
	if got := event(t, lines); got != EventChanged {
		t.Fatalf("event %q, want %q", got, EventChanged)
	}

	// The client leaving ends the handler, which gives up its subscription.
	leave()
	waittest.For(t, "the subscription closed", func() bool { return r.hub.Len() == 0 })
}

func TestEvents_Refused(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	r.want(r.do(http.MethodGet, "/api/songs/nope/events", nil), http.StatusNotFound)
	if r.hub.Len() != 0 {
		t.Fatal("an unknown song got a subscription")
	}

	// Shutdown ends the open streams, and refuses new ones with a hint to come back.
	lines, _ := r.stream(s.ID)
	r.hub.Close()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for range lines {
		}
	}()
	waittest.Done(t, "the stream ending", ended)
	w := r.do(http.MethodGet, "/api/songs/"+s.ID+"/events", nil)
	r.want(w, http.StatusServiceUnavailable)
	if w.Header().Get("Retry-After") == "" {
		t.Error("503 without Retry-After")
	}
}

func TestRating(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	take := s.rec.Takes[0]
	path := "/api/takes/" + take.ID + "/rating"
	for i, rating := range []int{1, -1, 0} {
		w := r.do(http.MethodPost, path, api.Rating{Rating: rating})
		if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
			t.Fatalf("rating %d: status %d body %q, want a bare 204", rating, w.Code, w.Body.String())
		}
		got, err := r.st.Take(t.Context(), take.ID)
		if err != nil || got.Rating != rating {
			t.Fatalf("stored rating %d (%v), want %d", got.Rating, err, rating)
		}
		if r.hub.count(s.ID) != i+1 {
			t.Fatalf("notifications %d, want %d", r.hub.count(s.ID), i+1)
		}
	}
	for name, body := range map[string]any{"too high": api.Rating{Rating: 2}, "too low": api.Rating{Rating: -2}, "not json": "+1"} {
		if w := r.do(http.MethodPost, path, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, w.Code)
		}
	}
	r.want(r.do(http.MethodPost, "/api/takes/nope/rating", api.Rating{Rating: 1}), http.StatusNotFound)
	if r.hub.count(s.ID) != 3 {
		t.Fatalf("notifications %d after refused requests, want 3", r.hub.count(s.ID))
	}
}

func TestAudio(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	path := "/api/takes/" + s.rec.Takes[0].ID + "/audio"

	w := r.do(http.MethodGet, path, nil)
	r.want(w, http.StatusOK)
	if w.Body.String() != s.audio {
		t.Fatalf("body %q, want %q", w.Body.String(), s.audio)
	}
	for header, want := range map[string]string{
		"Content-Type":   "audio/mpeg",
		"Cache-Control":  "private, max-age=31536000, immutable",
		"Accept-Ranges":  "bytes",
		"Content-Length": "10",
	} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("%s: %q, want %q", header, got, want)
		}
	}
	if w.Header().Get("Content-Disposition") != "" {
		t.Error("the player's audio is sent as an attachment")
	}

	// A player seeks with Range.
	w = r.do(http.MethodGet, path, nil, "Range", "bytes=2-5")
	r.want(w, http.StatusPartialContent)
	if w.Body.String() != "2345" || w.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("range: body %q, Content-Range %q", w.Body.String(), w.Header().Get("Content-Range"))
	}
	w = r.do(http.MethodGet, path, nil, "Range", "bytes=-3")
	if w.Code != http.StatusPartialContent || w.Body.String() != "789" {
		t.Fatalf("suffix range: %d %q", w.Code, w.Body.String())
	}
	if w = r.do(http.MethodGet, path, nil, "Range", "bytes=50-"); w.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("range past the end: status %d, want 416", w.Code)
	}

	// No audio yet, no such take.
	r.want(r.do(http.MethodGet, "/api/takes/"+s.rec.Takes[1].ID+"/audio", nil), http.StatusNotFound)
	r.want(r.do(http.MethodGet, "/api/takes/nope/audio", nil), http.StatusNotFound)
}

func TestAudio_NeverOutsideTheDataDirectory(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	take := s.rec.Takes[1]
	r.write("../secret.mp3", "not for the LAN")
	outside := filepath.Join(filepath.Dir(r.dataDir), "secret.mp3")
	if err := os.Symlink(outside, filepath.Join(r.dataDir, "audio", "link.mp3")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"../secret.mp3",
		"audio/../../secret.mp3",
		outside,          // absolute
		"audio/link.mp3", // a symlink out of the directory
		"audio/gone.mp3", // not there
		"audio",          // a directory
	} {
		r.setAudio(take, name)
		for _, route := range []string{"/audio", "/download"} {
			w := r.do(http.MethodGet, "/api/takes/"+take.ID+route, nil)
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "not for the LAN") {
				t.Errorf("%s of a take stored as %q: status %d body %q, want 404", route, name, w.Code, w.Body.String())
			}
		}
	}
	// The same take with a name inside the directory is served: the refusals above were about the names.
	r.setAudio(take, "audio/"+s.rec.Takes[0].ID+".mp3")
	r.want(r.do(http.MethodGet, "/api/takes/"+take.ID+"/audio", nil), http.StatusOK)
}

func TestDownload(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug: Zürich/Wien")
	path := "/api/takes/" + s.rec.Takes[0].ID + "/download"

	// The song's current lyrics are newer than the ones this take sings: the tag carries the take's.
	newer, err := r.st.AddLyrics(t.Context(), s.ID, "[verse]\nganz anders", "en")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.st.UseLyrics(t.Context(), s.ID, newer.ID); err != nil {
		t.Fatal(err)
	}

	w := r.do(http.MethodGet, path, nil)
	r.want(w, http.StatusOK)
	if got, want := w.Body.String(), "TAGGED:"+s.audio; got != want {
		t.Fatalf("body %q, want the tagged file %q", got, want)
	}
	want := tags.Tags{Title: "Nachtzug: Zürich/Wien", Artist: "Die Weichen", Language: "deu",
		Lyrics: "Der Zug rollt an\nund keiner steigt aus\n\nNachtzug"}
	if got := r.tagger.got; got.Title != want.Title || got.Artist != want.Artist || got.Lyrics != want.Lyrics ||
		got.Language != want.Language || got.Album != "" || got.Cover != nil {
		t.Fatalf("tag %+v, want %+v", got, want)
	}
	wantCD := `attachment; filename="Die Weichen - Nachtzug Z_rich Wien.mp3"; ` +
		`filename*=UTF-8''Die%20Weichen%20-%20Nachtzug%20Z%C3%BCrich%20Wien.mp3`
	if got := w.Header().Get("Content-Disposition"); got != wantCD {
		t.Errorf("Content-Disposition\n got %s\nwant %s", got, wantCD)
	}
	if got := w.Header().Get("Content-Type"); got != "audio/mpeg" {
		t.Errorf("Content-Type %q", got)
	}
	// A take nobody listened to has no times to give.
	if got := r.tagger.got.Synced; got != nil {
		t.Errorf("timed lyrics %+v for a take without lines", got)
	}
	if got := w.Header().Get("Content-Length"); got != "17" {
		t.Errorf("Content-Length %q, want the tagged file's 17", got)
	}
	// The tag follows the title: a renamed song must not download under its old name from a cache.
	if got := w.Header().Get("Cache-Control"); strings.Contains(got, "immutable") || strings.Contains(got, "max-age") {
		t.Errorf("Cache-Control %q on a file that changes with the song", got)
	}

	r.want(r.do(http.MethodGet, "/api/takes/"+s.rec.Takes[1].ID+"/download", nil), http.StatusNotFound)
	r.want(r.do(http.MethodGet, "/api/takes/nope/download", nil), http.StatusNotFound)
}

// The tag says how the take itself sounds: the music model's plan first, the style it was recorded in for the rest.
func TestDownload_Sound(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug")
	style, err := r.st.AddStyle(t.Context(), store.Style{SongID: s.ID, Summary: "loud", Caption: "loud", Genre: "Punk Rock",
		BPM: 180, Keyscale: "B♭ major"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(styleID, plan string) tags.Tags {
		t.Helper()
		rec, err := r.st.AddRecording(t.Context(), s.ID, s.lyrics.ID, styleID, []int64{1})
		if err != nil {
			t.Fatal(err)
		}
		take := rec.Takes[0]
		take.Plan, take.Seconds = plan, 181.5
		name := "audio/" + take.ID + ".mp3"
		r.setAudio(take, name)
		r.write(name, s.audio)
		r.want(r.do(http.MethodGet, "/api/takes/"+take.ID+"/download", nil), http.StatusOK)
		if got := r.tagger.got; got.Year != take.CreatedAt.Year() || got.Millis != 181500 {
			t.Errorf("year %d, length %d", got.Year, got.Millis)
		}
		return r.tagger.got
	}
	if got := get(style.ID, `{"bpm":176,"keyscale":"F# minor"}`); got.Genre != "Punk Rock" || got.BPM != 176 || got.Key != "F#m" {
		t.Errorf("with a plan: genre %q, tempo %d, key %q", got.Genre, got.BPM, got.Key)
	}
	if got := get(style.ID, ""); got.BPM != 180 || got.Key != "Bb" {
		t.Errorf("without a plan: tempo %d, key %q, want the style's", got.BPM, got.Key)
	}
	// A style from before genres were kept opens its caption with the genre.
	if got := get(s.style.ID, `{"keyscale":"H dur"}`); got.Genre != "Warm Folk" || got.BPM != 0 || got.Key != "" {
		t.Errorf("an old style: genre %q, tempo %d, key %q", got.Genre, got.BPM, got.Key)
	}
}

func TestTagKey(t *testing.T) {
	for in, want := range map[string]string{
		"a min": "Am", "Bb maj": "Bb", "B♭ major": "Bb", "f♯ minor": "F#m", "Am": "Am", "C": "C", "H dur": "", "": "",
	} {
		if got := tagKey(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	// The take was made in the plan's key, never in the style's instead.
	if _, key := tempoAndKey(`{"keyscale":"H dur"}`, store.Style{Keyscale: "C major"}); key != "" {
		t.Errorf("an unreadable plan: key %q, want none", key)
	}
}

func TestGenreOf(t *testing.T) {
	for caption, want := range map[string]string{
		"":                             "",
		"honky tonk, male tenor":       "Honky Tonk",
		"A slow folk ballad with harp": "",
		"Warm folk. Brushed drums":     "",
	} {
		if got := genreOf(store.Style{Caption: caption}); got != want {
			t.Errorf("%q: %q, want %q", caption, got, want)
		}
	}
}

func TestDownload_TimedLyrics(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug")
	take := s.rec.Takes[0]
	lines := []store.Line{
		{Index: 1, Text: "Der Zug rollt an", Section: "verse", State: store.LineSure, Start: 12.3456, End: 15},
		{Index: 2, Text: "und keiner steigt aus", Section: "verse", State: store.LineUnsung},
		// Sung before the line above it in the text: the times decide the order.
		{Index: 5, Text: "Nachtzug", Section: "chorus", State: store.LineUnsure, Start: 41, End: 44},
		{Index: 4, Text: "(Nachtzug)", Section: "chorus", Backing: true, State: store.LineSure, Start: 20.5, End: 22},
		{Index: 6, Text: "ooh", Section: "chorus", Backing: true, State: store.LineSure, Start: 44.0004, End: 45},
	}
	if err := r.st.SetLines(t.Context(), take.ID, lines, 0.8, 0); err != nil {
		t.Fatal(err)
	}

	r.want(r.do(http.MethodGet, "/api/takes/"+take.ID+"/download", nil), http.StatusOK)
	want := []tags.Synced{
		{Text: "Der Zug rollt an", Millis: 12346},
		{Text: "\n(Nachtzug)", Millis: 20500},
		{Text: "\nNachtzug", Millis: 41000},
		{Text: "\n(ooh)", Millis: 44000},
	}
	if got := r.tagger.got.Synced; !slices.Equal(got, want) {
		t.Errorf("timed lyrics\n got %#v\nwant %#v", got, want)
	}
	// The line the take does not sing is still part of the text.
	if got, want := r.tagger.got.Lyrics, "Der Zug rollt an\nund keiner steigt aus\n\nNachtzug"; got != want {
		t.Errorf("lyrics %q, want the whole text %q", got, want)
	}

	// Through the real tagger the times arrive as a SYLT frame.
	r.app.Tag = tags.Write
	w := r.do(http.MethodGet, "/api/takes/"+take.ID+"/download", nil)
	r.want(w, http.StatusOK)
	if body := w.Body.Bytes(); !bytes.Contains(body, []byte("SYLT")) || !bytes.HasSuffix(body, []byte(s.audio)) {
		t.Errorf("the tagged file has no SYLT frame or lost its audio: %d bytes", len(body))
	}

	// Lines that are all unsung give no frame at all.
	if err := r.st.SetLines(t.Context(), take.ID, lines[1:2], 0, 0); err != nil {
		t.Fatal(err)
	}
	w = r.do(http.MethodGet, "/api/takes/"+take.ID+"/download", nil)
	r.want(w, http.StatusOK)
	if bytes.Contains(w.Body.Bytes(), []byte("SYLT")) {
		t.Error("a SYLT frame for a take that sings no line")
	}
}

func TestDownload_UntitledInstrumental(t *testing.T) {
	r := newRig(t)
	s := r.newSong("", "")
	rec, err := r.st.AddRecording(t.Context(), s.ID, "", s.style.ID, []int64{0})
	if err != nil {
		t.Fatal(err)
	}
	r.setAudio(rec.Takes[0], "audio/"+s.rec.Takes[0].ID+".mp3")

	w := r.do(http.MethodGet, "/api/takes/"+rec.Takes[0].ID+"/download", nil)
	r.want(w, http.StatusOK)
	if got, want := w.Header().Get("Content-Disposition"), `attachment; filename="jamsession.mp3"; filename*=UTF-8''jamsession.mp3`; got != want {
		t.Errorf("Content-Disposition %q, want %q", got, want)
	}
	if got := r.tagger.got; got.Title != "" || got.Artist != "" || got.Lyrics != "" || got.Language != "" {
		t.Fatalf("tag %+v, want an empty one", got)
	}
}

func TestDownload_TaggerFails(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	r.tagger.err = errors.New("frame too large")
	w := r.do(http.MethodGet, "/api/takes/"+s.rec.Takes[0].ID+"/download", nil)
	r.want(w, http.StatusInternalServerError)
	// Nothing of the half-written file, and not as a download.
	if body := w.Body.String(); strings.Contains(body, "TAGGED") || strings.Contains(body, "frame") {
		t.Errorf("body %q", body)
	}
	if w.Header().Get("Content-Disposition") != "" {
		t.Error("an error sent as an attachment")
	}
}

func TestStatus(t *testing.T) {
	r := newRig(t)
	r.rec.status = api.Status{Worker: api.WorkerBusy, Model: "flash", Waiting: 2}
	w := r.do(http.MethodGet, "/api/status", nil)
	r.want(w, http.StatusOK)
	if got := decode[api.Status](t, w); got != r.rec.status {
		t.Fatalf("status %+v, want %+v", got, r.rec.status)
	}
}
