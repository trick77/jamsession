package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// Take ids as the service issues them: 32 hex characters.
const (
	idA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	idB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	idC = "cccccccccccccccccccccccccccccccc"
)

type fakeSong struct {
	status   string
	seed     int64
	events   []map[string]any
	progress map[string]any
	flac     []byte // nil: no audio yet, the export answers 400
}

// fakeMusic is the music service as far as the worker uses it.
type fakeMusic struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	songs       map[string]*fakeSong
	info        map[string]any
	config      map[string]any
	down        int               // when set, every route answers this status
	createReply func() (int, any) // nil: start nextIDs
	nextIDs     []string
	created     []map[string]any
	calls       map[string]int // "METHOD path" → count
	sinces      []string       // the since of every events call
	stops       []string
	flacGate    chan struct{} // when set, the export waits for it
	flacCalls   int
	// createGate, when set, holds every create until it closes; createEntered gets a value per create that waits.
	createGate    chan struct{}
	createEntered chan struct{}
	// retakes are the bodies of the retake calls, each with the song it named under "of".
	retakes     []map[string]any
	retakeReply func(n int) (int, any) // nil, or a status of 0 for the n-th call: start the next of nextIDs
	// The transcriber: whether it is set up, the uploads' bytes with their headers, the length an upload has, the
	// answer to a score call (nil: abc), and the songs deleted.
	transcriber   bool
	uploads       []upload
	uploadReply   func() (int, any) // nil: add the song idA
	uploadSeconds float64
	abc           string
	scoreReply    func() (int, any)
	deleted       []string
	// scoreGate, when set, holds every score call until it closes; scoreEntered gets a value per call that waits.
	scoreGate    chan struct{}
	scoreEntered chan struct{}
}

type upload struct{ body, contentType, name string }

// gateScore is gateCreate for the score calls.
func (f *fakeMusic) gateScore() (open func()) {
	gate := make(chan struct{})
	f.mu.Lock()
	f.scoreGate, f.scoreEntered = gate, make(chan struct{}, 16)
	f.mu.Unlock()
	open = sync.OnceFunc(func() { close(gate) })
	f.t.Cleanup(open)
	return open
}

// library is the ids uploaded and not deleted, and how many were deleted.
func (f *fakeMusic) library() (left []string, deleted int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.songs {
		left = append(left, id)
	}
	return left, len(f.deleted)
}

func (f *fakeMusic) retaken() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.retakes...)
}

// gateCreate makes the service answer a create only once the returned function is called. The test's end calls it
// too, so a test that fails early does not leave a request hanging.
func (f *fakeMusic) gateCreate() (open func()) {
	gate := make(chan struct{})
	f.mu.Lock()
	f.createGate, f.createEntered = gate, make(chan struct{}, 16)
	f.mu.Unlock()
	open = sync.OnceFunc(func() { close(gate) })
	f.t.Cleanup(open)
	return open
}

func (f *fakeMusic) createdCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.created)
}

func newFakeMusic(t *testing.T) *fakeMusic {
	t.Helper()
	f := &fakeMusic{
		t: t, songs: map[string]*fakeSong{}, calls: map[string]int{},
		info:   map[string]any{"readiness": "ready", "busy": false, "model": "yue2"},
		config: map[string]any{"model": "flash"},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMusic) add(id string, s *fakeSong) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.songs[id] = s
}

// update changes a song under the fake's lock.
func (f *fakeMusic) update(id string, fn func(*fakeSong)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.songs[id])
}

func (f *fakeMusic) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeMusic) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls[r.Method+" "+r.URL.Path]++
	if f.down != 0 {
		status := f.down
		f.mu.Unlock()
		reply(w, status, map[string]any{"error": "models are loading"})
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/api/info":
		v := f.info
		f.mu.Unlock()
		reply(w, 200, v)
	case r.URL.Path == "/api/service/config":
		v := f.config
		f.mu.Unlock()
		reply(w, 200, v)
	case r.URL.Path == "/api/cover":
		v := map[string]any{"ready": f.transcriber}
		f.mu.Unlock()
		reply(w, 200, v)
	case r.URL.Path == "/api/library/upload" && r.Method == http.MethodPost:
		f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.uploads = append(f.uploads, upload{string(body), r.Header.Get("Content-Type"), r.Header.Get("X-Filename")})
		if f.uploadReply != nil {
			status, v := f.uploadReply()
			f.mu.Unlock()
			reply(w, status, v)
			return
		}
		samples := int(f.uploadSeconds * sampleRate)
		f.songs[idA] = &fakeSong{status: "complete", events: []map[string]any{
			ev(1, "audio", map[string]any{"start": 0, "end": samples, "sample_rate": sampleRate}),
			ev(2, "status", map[string]any{"status": "complete", "samples": samples}),
		}}
		f.mu.Unlock()
		reply(w, 200, map[string]any{"id": idA, "status": "complete", "options": map[string]any{"seed": 5}})
	case r.URL.Path == "/api/library" && r.Method == http.MethodPost:
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		known := body["action"] == "delete_song" && f.songs[body["id"]] != nil
		if known {
			delete(f.songs, body["id"])
			f.deleted = append(f.deleted, body["id"])
		}
		f.mu.Unlock()
		if !known {
			reply(w, 400, map[string]any{"error": "'" + body["id"] + "'"})
			return
		}
		reply(w, 200, map[string]any{"workspaces": []any{}, "playlists": []any{}})
	case r.URL.Path == "/api/sessions" && r.Method == http.MethodPost:
		f.create(w, r)
	case len(parts) >= 3 && parts[0] == "api" && parts[1] == "sessions":
		f.session(w, r, parts[2], strings.Join(parts[3:], "/"))
	default:
		f.mu.Unlock()
		reply(w, 404, map[string]any{"error": "no such route"})
	}
}

// create and session are entered with mu held and release it.
func (f *fakeMusic) create(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.created = append(f.created, body)
	if gate := f.createGate; gate != nil {
		// The service has the request and answers late. It does not give up when the caller does: its takes render.
		f.mu.Unlock()
		f.createEntered <- struct{}{}
		<-gate
		f.mu.Lock()
	}
	if f.createReply != nil {
		status, v := f.createReply()
		f.mu.Unlock()
		reply(w, status, v)
		return
	}
	seed := int64(1000)
	if s, ok := body["seed"].(float64); ok {
		seed = int64(s)
	}
	ids := f.nextIDs
	f.nextIDs = nil
	for i, id := range ids {
		status := "queued"
		if i == 0 {
			status = "running"
		}
		f.songs[id] = &fakeSong{status: status, seed: seed + int64(i)}
	}
	f.mu.Unlock()
	reply(w, 200, map[string]any{
		"id": ids[0], "status": "running", "options": map[string]any{"seed": seed}, "batch": ids,
	})
}

func (f *fakeMusic) session(w http.ResponseWriter, r *http.Request, id, rest string) {
	s := f.songs[id]
	if s == nil {
		f.mu.Unlock()
		status := 404
		if r.Method == http.MethodPost {
			status = 400 // the service's answer for a POST that names an unknown song
		}
		reply(w, status, map[string]any{"error": "unknown session or range"})
		return
	}
	object := map[string]any{"id": id, "status": s.status, "options": map[string]any{"seed": s.seed}}
	switch rest {
	case "":
		f.mu.Unlock()
		reply(w, 200, object)
	case "events":
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		f.sinces = append(f.sinces, r.URL.Query().Get("since"))
		page := []map[string]any{}
		for _, e := range s.events {
			if seq := e["seq"].(int); int64(seq) > since && len(page) < pageSize {
				page = append(page, e)
			}
		}
		out := map[string]any{"events": page, "status": s.status}
		if r.URL.Query().Get("progress") == "1" {
			out["progress"] = s.progress
		}
		f.mu.Unlock()
		reply(w, 200, out)
	case "stop":
		f.stops = append(f.stops, id)
		s.status = "stopped"
		object["status"] = "stopped"
		f.mu.Unlock()
		reply(w, 200, object)
	case "flac":
		f.flacCalls++
		gate, data := f.flacGate, s.flac
		f.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		if data == nil {
			reply(w, 400, map[string]any{"error": "no audio yet"})
			return
		}
		w.Header().Set("Content-Type", "audio/flac")
		_, _ = w.Write(data)
	case "score":
		gate, abc, answer := f.scoreGate, f.abc, f.scoreReply
		f.mu.Unlock()
		if gate != nil {
			// The service transcribes to the end, whether the caller still listens or not.
			f.scoreEntered <- struct{}{}
			<-gate
		}
		if answer != nil {
			status, v := answer()
			reply(w, status, v)
			return
		}
		reply(w, 200, map[string]any{"abc": abc, "source": "sheetsage2", "seconds": 30.0})
	case "retake":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["of"] = id
		f.retakes = append(f.retakes, body)
		if f.retakeReply != nil {
			if status, v := f.retakeReply(len(f.retakes)); status != 0 {
				f.mu.Unlock()
				reply(w, status, v)
				return
			}
		}
		made := f.nextIDs[0]
		f.nextIDs = f.nextIDs[1:]
		seed := int64(body["seed"].(float64))
		f.songs[made] = &fakeSong{status: "queued", seed: seed}
		f.mu.Unlock()
		// The new song's object, as a control answers: its batch is itself.
		reply(w, 200, map[string]any{
			"id": made, "status": "queued", "options": map[string]any{"seed": seed}, "batch": []string{made},
		})
	default:
		f.mu.Unlock()
		reply(w, 404, map[string]any{"error": "no such route"})
	}
}

// ev builds one event of the service's log.
func ev(seq int, kind string, fields map[string]any) map[string]any {
	e := map[string]any{"seq": seq, "event": kind, "id": "x"}
	for k, v := range fields {
		e[k] = v
	}
	return e
}

// rig is a worker in front of a fake music service.
type rig struct {
	t     *testing.T
	music *fakeMusic
	srv   *Server
	http  *httptest.Server
	lock  string
	tmp   string
	// encodes counts the encoder's runs.
	encMu   sync.Mutex
	encodes int
}

// copyEncode stands in for ffmpeg: the "MP3" is the FLAC's bytes behind a marker.
func (g *rig) copyEncode(_ context.Context, src, dst string) error {
	g.encMu.Lock()
	g.encodes++
	g.encMu.Unlock()
	raw, err := os.ReadFile(src) // #nosec G304 -- a test's temp file
	if err != nil {
		return err
	}
	return os.WriteFile(dst, append([]byte("mp3:"), raw...), 0o600)
}

func (g *rig) encodeCount() int {
	g.encMu.Lock()
	defer g.encMu.Unlock()
	return g.encodes
}

func newRig(t *testing.T, change func(*Config, *rig)) *rig {
	t.Helper()
	g := &rig{t: t, music: newFakeMusic(t)}
	dir := t.TempDir()
	g.lock = filepath.Join(dir, "models", ".render.lock")
	g.tmp = filepath.Join(dir, "tmp")
	// Poll: the watcher's pace, not a wait; the tests wait on what it does.
	cfg := Config{
		Name: "mac", Version: "1.2.3", MusicURL: g.music.srv.URL + "/", TmpDir: g.tmp, LockPath: g.lock,
		Encode: g.copyEncode, Poll: 5 * time.Millisecond,
	}
	if change != nil {
		change(&cfg, g)
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	g.srv = srv
	g.http = httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		g.http.Close()
		srv.Close()
	})
	return g
}

// do sends one request and returns the status and the body.
func (g *rig) do(method, path string, body any, header ...string) (int, []byte, http.Header) {
	g.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			g.t.Fatal(err)
		}
		rd = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(waittest.Context(g.t), method, g.http.URL+path, rd)
	if err != nil {
		g.t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	return resp.StatusCode, raw, resp.Header
}

// getTake reads one take and fails unless the worker answers 200.
func (g *rig) getTake(id string) workerapi.Take {
	g.t.Helper()
	status, raw, _ := g.do(http.MethodGet, workerapi.TakePath(id), nil)
	if status != 200 {
		g.t.Fatalf("GET take %s: %d %s", id, status, raw)
	}
	var out workerapi.Take
	if err := json.Unmarshal(raw, &out); err != nil {
		g.t.Fatal(err)
	}
	return out
}

func errorOf(t *testing.T, raw []byte) string {
	t.Helper()
	var e workerapi.Error
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatalf("no error body: %s", raw)
	}
	return e.Error
}

// lockFree says whether the render lock can be taken right now (and gives it straight back).
func lockFree(path string) bool {
	f, err := os.Open(path) // #nosec G304 -- a test's temp file
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	defer func() { _ = f.Close() }()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// holdLock takes the render lock as another tool on the Mac would.
func holdLock(t *testing.T, path string) (release func()) {
	t.Helper()
	f, err := flockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return func() { _ = f.Close() }
}

func mustJSON[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return v
}

func sprint(v any) string { return fmt.Sprint(v) }
