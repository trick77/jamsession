// Command server runs jamsession on the Pi: the UI and its API. Songs are rendered elsewhere (the Mac), never here.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
	_ "time/tzdata" // the distroless image ships no zoneinfo; TZ from .env must load anyway

	"github.com/trick77/ship/kit/env"
	"github.com/trick77/ship/kit/httpx"
	"github.com/trick77/ship/kit/logging"
	"github.com/trick77/ship/kit/run"
	"github.com/trick77/ship/kit/version"
	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/app"
	"github.com/trick77/jamsession/backend/internal/chat"
	"github.com/trick77/jamsession/backend/internal/events"
	"github.com/trick77/jamsession/backend/internal/render"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
	"github.com/trick77/jamsession/backend/internal/tags"
	"github.com/trick77/jamsession/backend/web"
)

// csp: scripts and connections from this origin only, no framing. Covers are generated images, songs audio files:
// both may come as blobs.
const csp = "default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

var healthcheckFlag = flag.Bool("healthcheck", false, "probe the local /readyz and exit 0 (ready) or 1 (not)")

// listenAddr is BACKEND_ADDR, :8080 by default (the image's port). Read apart from the rest of the config: the
// healthcheck needs nothing else.
func listenAddr() string {
	if a := os.Getenv("BACKEND_ADDR"); a != "" {
		return a
	}
	return ":8080"
}

func main() {
	flag.Parse()
	if *healthcheckFlag {
		os.Exit(httpx.Healthcheck(httpx.LocalURL(listenAddr(), "/readyz")))
	}
	if err := serve(); err != nil {
		slog.Error("fatal", logging.Err(err))
		os.Exit(1)
	}
}

func serve() error {
	addr := listenAddr()
	e := env.New(os.Getenv)
	level := e.String("BACKEND_LOG_LEVEL", "info")
	dataDir := e.String("BACKEND_DATA_DIR", "/data")
	workerURL := e.String("BACKEND_WORKER_URL", "")
	chatModel := e.String("BACKEND_CHAT_MODEL", "glm-5.3-flash")
	writeModel := e.String("BACKEND_WRITE_MODEL", "claude-fable-5-2")
	if err := e.Err(); err != nil {
		return err
	}
	log, err := logging.Setup(logging.Options{Level: level, LevelVar: "BACKEND_LOG_LEVEL"})
	if err != nil {
		return err
	}
	ctx, stop := run.Context(context.Background())
	defer stop()
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	static, err := web.Handler()
	if err != nil {
		return err
	}
	worker, err := render.NewClient(workerURL, nil)
	if err != nil {
		return fmt.Errorf("BACKEND_WORKER_URL: %w", err)
	}
	// One client per model: each resolves its own provider and that provider's key from the environment.
	chatLLM, err := llmwire.FromEnv(chatModel, llmwire.Config{})
	if err != nil {
		return fmt.Errorf("BACKEND_CHAT_MODEL: %w", err)
	}
	writeLLM, err := llmwire.FromEnv(writeModel, llmwire.Config{})
	if err != nil {
		return fmt.Errorf("BACKEND_WRITE_MODEL: %w", err)
	}

	hub := events.New()
	queue := render.New(st, worker, hub, dataDir, log, render.Options{})
	talker := chat.New(chat.Config{
		Store:    st,
		Studio:   studio.New(writeLLM, writeModel, st, log),
		Recorder: queue,
		Notifier: hub,
		LLM:      chatLLM,
		Model:    chatModel,
		Log:      log,
	})
	// The queue and the answers being written outlive the HTTP server by a moment and must be over before the
	// store closes (the deferred Close above runs last).
	var bg sync.WaitGroup
	bg.Go(func() { _ = queue.Run(ctx) })
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := talker.Shutdown(sctx); err != nil {
			log.Warn("answers cut short at shutdown", logging.Err(err))
		}
		stop() // the queue ends with ctx; after a failed start nothing else has ended it
		bg.Wait()
	}()

	a := &app.App{Store: st, Talker: talker, Recorder: queue, Events: hub, DataDir: dataDir, Tag: tags.Write, Log: log}
	// In request order. CrossOrigin matters more than usual here: there is no sign-in, so a write route would
	// otherwise take a form post from any page a LAN user has open.
	srv := httpx.NewServer(addr, httpx.Chain(a.Handler(static),
		httpx.AccessLog(log, httpx.AccessLogOptions{}),
		httpx.SecurityHeaders(csp),
		httpx.Recover(log),
		httpx.CrossOrigin,
	))
	// Open event streams never end by themselves and would hold the drain to its timeout.
	srv.RegisterOnShutdown(hub.Close)

	log.Info("listening", "addr", addr, "version", version.String(), "data", dataDir)
	err = httpx.Serve(ctx, srv, 10*time.Second)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil // past the drain: open connections cut, the process still exits as asked
	}
	return err
}
