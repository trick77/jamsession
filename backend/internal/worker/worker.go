// Package worker is the Mac's side of workerapi: a thin HTTP proxy in front of the local music service. It keeps no
// song of its own; a take's id is the service's. What it adds is the MP3 (the service's lossless file, encoded
// here) and the render lock that keeps the Mac's other GPU tools away while a take records or is listened to.
package worker

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// Config is everything the worker needs; cmd/worker fills it from the environment.
type Config struct {
	// Name and Version are reported by /v1/info.
	Name, Version string
	// MusicURL is the music service's address, without a trailing path ("http://127.0.0.1:23765").
	MusicURL string
	// TmpDir holds the encoded MP3s, one per take.
	TmpDir string
	// LockPath is the advisory lock file the Mac's GPU tools share.
	LockPath string
	// Encode turns the service's FLAC into the MP3 the app fetches.
	Encode EncodeFunc
	// AlignDir is the aligner's project directory and Align runs it; without either, or while the directory is
	// not there, the worker cannot listen for lines and says so in /v1/info.
	AlignDir string
	Align    AlignFunc
	// Poll is how often the worker asks the service about the takes the lock is held for; 0 means 2 s.
	Poll time.Duration
	Log  *slog.Logger
}

// Server answers the workerapi routes.
type Server struct {
	cfg   Config
	log   *slog.Logger
	music *music

	// ctx ends with Close: the watcher and running encodes stop on it, never on one request's context.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.Mutex
	closed    bool
	takes     map[string]*take
	encodes   map[string]*encodeCall
	lock      *os.File            // the render lock while it is ours
	holds     int                 // record requests between taking the lock and knowing their takes
	pending   map[string]struct{} // takes the lock is held for
	listening bool                // the lock is held for a lines or tunes request, which shares it with no take
	watching  bool
	answers   map[string]*answer // record requests by their key, under way or answered
	answered  []string           // the keys of the answered ones, oldest first

	// What the service last said about its transcriber, when, and whether it is being asked right now.
	tunesReady, tunesAsking bool
	tunesAt                 time.Time

	// listener holds a value while a lines or tunes request is at work: the next one waits for the slot.
	listener chan struct{}
	// tuneBytes is workerapi.MaxTuneBytes; a test sets less.
	tuneBytes int64
}

// takeID is the service's id format. Checked on every route: an id also names a file in TmpDir.
var takeID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// New makes the server and clears what an interrupted encode left in TmpDir.
func New(cfg Config) (*Server, error) {
	switch {
	case cfg.MusicURL == "":
		return nil, errors.New("worker: no music service address")
	case cfg.TmpDir == "":
		return nil, errors.New("worker: no temp directory")
	case cfg.LockPath == "":
		return nil, errors.New("worker: no render lock path")
	case cfg.Encode == nil:
		return nil, errors.New("worker: no encoder")
	}
	if cfg.Poll <= 0 {
		cfg.Poll = 2 * time.Second
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if err := os.MkdirAll(cfg.TmpDir, 0o700); err != nil {
		return nil, err
	}
	entries, _ := os.ReadDir(cfg.TmpDir)
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, partSuffix) || strings.HasSuffix(n, flacSuffix) ||
			strings.HasSuffix(n, lyricsSuffix) || strings.HasSuffix(n, tuneSuffix) {
			_ = os.Remove(filepath.Join(cfg.TmpDir, n))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		cfg: cfg, log: cfg.Log, music: newMusic(cfg.MusicURL), ctx: ctx, cancel: cancel,
		takes: map[string]*take{}, encodes: map[string]*encodeCall{}, pending: map[string]struct{}{},
		answers: map[string]*answer{}, listener: make(chan struct{}, 1), tuneBytes: workerapi.MaxTuneBytes,
	}
	s.prune()
	return s, nil
}

// Close stops the watcher, running encodes and a running aligner and frees the render lock: another tool must not
// find it held by a worker that no longer watches its takes.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = map[string]struct{}{}
	s.unlock()
}

// Handler is the workerapi routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+workerapi.PathInfo, s.info)
	mux.HandleFunc("POST "+workerapi.PathTakes, s.record)
	mux.HandleFunc("GET "+workerapi.PathTakes+"/{id}", s.oneTake(s.show))
	mux.HandleFunc("POST "+workerapi.PathTakes+"/{id}/stop", s.oneTake(s.stop))
	mux.HandleFunc("GET "+workerapi.PathTakes+"/{id}/audio.mp3", s.oneTake(s.audio))
	mux.HandleFunc("POST "+workerapi.PathTakes+"/{id}/retake", s.oneTake(s.retake))
	mux.HandleFunc("POST "+workerapi.PathTakes+"/{id}/lines", s.oneTake(s.lines))
	mux.HandleFunc("POST "+workerapi.PathTunes, s.tunes)
	return mux
}

// oneTake refuses an id the service could not have issued before it reaches the service or the disk.
func (s *Server) oneTake(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !takeID.MatchString(id) {
			httpx.WriteError(w, http.StatusNotFound, "unknown take")
			return
		}
		h(w, r, id)
	}
}

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out := workerapi.Info{Name: s.cfg.Name, Version: s.cfg.Version, Lines: s.canAlign()}
	// The worker itself answers either way: a service that is down is a state to report, not an error.
	if in, err := s.music.info(ctx); err == nil {
		out.Ready = in.Readiness == "ready"
		out.Busy = in.Busy
		out.Tunes = s.canTune()
		out.Model = in.Model
		if out.Model == "" {
			out.Model = s.music.startedModel(ctx)
		}
	}
	out.Busy = out.Busy || s.lockBusy()
	httpx.WriteJSON(w, http.StatusOK, out)
}

// fail answers a request the service refused. 503 keeps its meaning for the app: nothing is lost, ask again.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var up *upstreamError
	switch {
	case r.Context().Err() != nil:
		// The caller is gone; nobody reads a reply.
	case errors.As(err, &up) && up.unavailable():
		httpx.WriteError(w, http.StatusServiceUnavailable, "music service not ready: "+up.msg)
	case errors.As(err, &up) && up.status == http.StatusBadRequest:
		httpx.WriteError(w, http.StatusBadRequest, up.msg)
	case errors.As(err, &up) && up.status == http.StatusNotFound:
		httpx.WriteError(w, http.StatusNotFound, "unknown take")
	case errors.As(err, &up):
		httpx.WriteError(w, http.StatusBadGateway, "music service: "+up.msg)
	default:
		httpx.ServerError(w, r, err, "worker failed")
	}
}
