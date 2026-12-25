// Command worker runs on the Mac, next to the music service: the HTTP API the app on the Pi drives to record takes
// and fetch them as MP3. Native, not in a container: the music service needs the Mac's GPU, and the worker shares
// that GPU's render lock with the Mac's other tools.
//
// Config from the environment:
//
//	WORKER_LISTEN       address to listen on (":8440"); LAN only, no token and no TLS
//	WORKER_MUSIC_URL    the music service ("http://127.0.0.1:23765")
//	WORKER_NAME         name reported to the app (the host name)
//	WORKER_TMP          where encoded MP3s are kept (below the system's temp directory)
//	WORKER_RENDER_LOCK  lock file shared with the Mac's other GPU tools ("~/models/.render.lock")
//	WORKER_ALIGN_DIR    the aligner's project directory, which finds the sung lines of a take (none: no aligner)
//	WORKER_UV           the uv binary that runs the aligner, a name on PATH or a path ("uv")
//	WORKER_LOG_LEVEL    debug, info, warn or error ("info")
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/trick77/ship/kit/env"
	"github.com/trick77/ship/kit/httpx"
	"github.com/trick77/ship/kit/logging"
	"github.com/trick77/ship/kit/run"
	"github.com/trick77/ship/kit/version"

	"github.com/trick77/jamsession/backend/internal/worker"
)

func main() {
	if err := serve(); err != nil {
		slog.Error("fatal", logging.Err(err))
		os.Exit(1)
	}
}

func expand(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return p
}

func serve() error {
	host, _ := os.Hostname()
	host = strings.SplitN(host, ".", 2)[0]

	e := env.New(os.Getenv)
	listen := e.String("WORKER_LISTEN", ":8440")
	musicURL := e.URL("WORKER_MUSIC_URL", "http://127.0.0.1:23765")
	name := e.String("WORKER_NAME", host)
	tmp := expand(e.String("WORKER_TMP", filepath.Join(os.TempDir(), "worker-takes")))
	lock := expand(e.String("WORKER_RENDER_LOCK", "~/models/.render.lock"))
	alignDir := expand(e.String("WORKER_ALIGN_DIR", ""))
	uv := expand(e.String("WORKER_UV", "uv"))
	level := e.String("WORKER_LOG_LEVEL", "info")
	if err := e.Err(); err != nil {
		return err
	}
	log, err := logging.Setup(logging.Options{Level: level, LevelVar: "WORKER_LOG_LEVEL"})
	if err != nil {
		return err
	}
	// At start, not at the first take: a worker that cannot encode would record songs nobody can fetch.
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return fmt.Errorf("ffmpeg not found on PATH (%s): brew install ffmpeg", os.Getenv("PATH"))
	}

	ctx, stop := run.Context(context.Background())
	defer stop()
	keepAwake(ctx, log)

	// Unlike ffmpeg no reason to stay down: a worker without the aligner still records, and says so in /v1/info.
	var align worker.AlignFunc
	if alignDir != "" {
		if alignDir, err = filepath.Abs(alignDir); err != nil {
			return err
		}
		if bin, err := exec.LookPath(uv); err != nil {
			log.Error("uv not found: no aligner (set WORKER_UV to its path)", "uv", uv, "path", os.Getenv("PATH"))
		} else {
			uv = bin
			align = worker.Aligner(bin, alignDir)
		}
	}

	srv, err := worker.New(worker.Config{
		Name: name, Version: version.String(), MusicURL: musicURL.String(), TmpDir: tmp, LockPath: lock,
		Encode: worker.FFmpeg(ffmpeg), AlignDir: alignDir, Align: align, Log: log,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	// In request order. CrossOrigin because there is no token: without it any page open in a LAN browser could
	// start takes with a form post.
	hs := httpx.NewServer(listen, httpx.Chain(srv.Handler(),
		httpx.AccessLog(log, httpx.AccessLogOptions{}),
		httpx.Recover(log),
		httpx.CrossOrigin,
	))
	log.Info("listening", "addr", listen, "name", name, "version", version.String(), "music", musicURL.String(),
		"tmp", tmp, "render_lock", lock, "ffmpeg", ffmpeg, "align_dir", alignDir, "uv", uv, "aligner", align != nil)
	err = httpx.Serve(ctx, hs, 10*time.Second)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil // past the drain: open connections cut, the process still exits as asked
	}
	return err
}

// keepAwake stops the Mac from sleeping for as long as this process lives: a take runs in the music service, which
// knows nothing of the app waiting for it. -w ties caffeinate to our pid, so it ends with us even after a kill.
func keepAwake(ctx context.Context, log *slog.Logger) {
	bin, err := exec.LookPath("caffeinate")
	if err != nil {
		log.Warn("caffeinate not found: the Mac may sleep mid-take")
		return
	}
	cmd := exec.CommandContext(ctx, bin, "-i", "-s", "-w", strconv.Itoa(os.Getpid())) // #nosec G204 -- fixed arguments
	if err := cmd.Start(); err != nil {
		log.Warn("caffeinate did not start: the Mac may sleep mid-take", logging.Err(err))
		return
	}
	go func() { _ = cmd.Wait() }()
}
