package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

const (
	tuneSuffix = ".tune"

	// tuneLimit bounds an upload plus a transcription that hangs; a transcription takes a fraction of the song's length.
	tuneLimit = 30 * time.Minute
	// removeLimit bounds the removal of an upload, which also happens while the worker shuts down.
	removeLimit = 10 * time.Second

	// msgTuneWait is logged by a tunes request that found another listening under way, before it waits for its turn.
	msgTuneWait = "tunes request waits for the listening under way"

	// The service answers whether it can transcribe by starting the transcriber's Python, most of a second on an idle
	// Mac, while the app asks for /v1/info every few seconds and waits two. So the last answer is kept: long once
	// the transcriber is there, shorter while somebody may be installing it.
	tunesKeepReady  = 10 * time.Minute
	tunesKeepAbsent = time.Minute
)

// errNoTunes: the service has no transcriber.
var errNoTunes = errors.New("the music service cannot transcribe")

// noTuneError is a recording nothing can follow, for good.
type noTuneError struct{ msg string }

func (e *noTuneError) Error() string { return e.msg }

// canTune says whether the service could transcribe when last asked, and asks again in the background when that is
// long ago. Before the first answer it says no.
func (s *Server) canTune() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := tunesKeepAbsent
	if s.tunesReady {
		keep = tunesKeepReady
	}
	if !s.closed && !s.tunesAsking && (s.tunesAt.IsZero() || time.Since(s.tunesAt) > keep) {
		s.tunesAsking = true
		s.wg.Go(func() {
			ready, err := s.music.transcribes(s.ctx)
			s.mu.Lock()
			defer s.mu.Unlock()
			s.tunesAsking = false
			if err == nil { // else the last answer stands and the next info asks again
				s.tunesReady, s.tunesAt = ready, time.Now()
			}
		})
	}
	return s.tunesReady
}

// occupied is why a recording cannot be listened to for now, as far as that shows before its file is taken in. It is
// asked again under the lock: this one only spares the app sending a large file every half minute of a render.
func (s *Server) occupied(ctx context.Context) error {
	s.mu.Lock()
	listening, held := s.listening, s.lock != nil
	s.mu.Unlock()
	switch {
	case listening: // waits for its turn instead
		return nil
	case held: // another tool's hold shows only to a try, see lockBusy
		return &upstreamError{status: http.StatusServiceUnavailable, msg: "busy with a take"}
	}
	return s.idle(ctx)
}

// idle is why the service cannot transcribe right now; nil when it can.
func (s *Server) idle(ctx context.Context) error {
	in, err := s.music.info(ctx)
	switch {
	case err != nil:
		return err
	case in.Readiness != "ready":
		return &upstreamError{status: http.StatusServiceUnavailable, msg: "models are loading"}
	case in.Busy: // a song of another program: the service would transcribe beside it
		return &upstreamError{status: http.StatusServiceUnavailable, msg: "busy with another song"}
	}
	return nil
}

func (s *Server) tunes(w http.ResponseWriter, r *http.Request) {
	if err := s.occupied(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	// Taken in before the wait for a turn: a slow sender holds up nobody.
	audio, ok := s.receive(w, r)
	if !ok {
		return
	}
	defer func() { _ = os.Remove(audio) }() // #nosec G703 -- the temp file made by receive

	release, ok := s.turn(w, r, msgTuneWait, "the tune")
	if !ok {
		return
	}
	defer release() // a panic below must not keep the lock

	// Not the request's cancellation: the service transcribes to the end whether anyone listens or not, and only then
	// is the GPU free and the upload removable. Only the worker's own end stops the calls.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), tuneLimit)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	started := time.Now()
	out, err := s.transcribe(ctx, r.Context().Done(), audio, r.Header.Get("Content-Type"))
	release()
	var no *noTuneError
	var up *upstreamError
	switch {
	case err == nil:
		s.log.Info("tune written down", "seconds", out.Seconds, "took", time.Since(started).Round(time.Millisecond))
		httpx.WriteJSON(w, http.StatusOK, out)
	case r.Context().Err() != nil:
		// The caller is gone; nobody reads a reply.
	case s.ctx.Err() != nil:
		httpx.WriteError(w, http.StatusServiceUnavailable, "worker is shutting down")
	case errors.Is(err, errNoTunes):
		httpx.WriteError(w, workerapi.StatusNoTunes, errNoTunes.Error())
	case errors.As(err, &no):
		httpx.WriteError(w, workerapi.StatusNoTune, no.msg)
	case errors.As(err, &up) && !up.unavailable():
		// Never fail's 400 and 404, which speak of the caller's request and of a take.
		httpx.WriteError(w, http.StatusBadGateway, "music service: "+up.msg)
	default:
		s.fail(w, r, err)
	}
}

// receive keeps the request's body in a new file in TmpDir, which the caller removes. When ok is false the request is
// answered and there is no file.
func (s *Server) receive(w http.ResponseWriter, r *http.Request) (path string, ok bool) {
	tooLarge := func() {
		httpx.WriteError(w, workerapi.StatusTuneTooLarge, fmt.Sprintf("the file has more than %d bytes", s.tuneBytes))
	}
	if r.ContentLength > s.tuneBytes {
		tooLarge()
		return "", false
	}
	dst, err := os.CreateTemp(s.cfg.TmpDir, "*"+tuneSuffix)
	if err != nil {
		httpx.ServerError(w, r, err, "recording not kept")
		return "", false
	}
	n, err := io.Copy(dst, http.MaxBytesReader(w, r.Body, s.tuneBytes))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > 0 {
		return dst.Name(), true
	}
	_ = os.Remove(dst.Name()) // #nosec G703 -- the temp file made above
	var large *http.MaxBytesError
	var disk *fs.PathError
	switch {
	case err == nil:
		httpx.WriteError(w, workerapi.StatusNoTune, "the file is empty")
	case errors.As(err, &large):
		tooLarge()
	case errors.As(err, &disk):
		httpx.ServerError(w, r, err, "recording not kept")
	default:
		httpx.WriteError(w, http.StatusBadRequest, "the upload broke off")
	}
	return "", false
}

// transcribe has the service write down the melody of the audio file. The file is in the service's library only for as
// long as that takes. Once left closes nothing new is begun: nobody waits for the answer any more.
func (s *Server) transcribe(ctx context.Context, left <-chan struct{}, audio, contentType string) (workerapi.Tune, error) {
	if err := s.idle(ctx); err != nil {
		return workerapi.Tune{}, err
	}
	ready, err := s.music.transcribes(ctx)
	if err != nil {
		return workerapi.Tune{}, err
	}
	if !ready {
		return workerapi.Tune{}, errNoTunes
	}
	if isClosed(left) {
		return workerapi.Tune{}, context.Canceled
	}

	id, err := s.music.upload(ctx, audio, contentType)
	if err != nil {
		return workerapi.Tune{}, refused(err)
	}
	defer func() {
		// Also when ctx has ended: what is not removed now stays in the service's library.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeLimit)
		defer cancel()
		if err := s.music.remove(rctx, id); err != nil {
			s.log.Warn("recording left in the music service's library", "id", id, "err", err)
		}
	}()

	// The length before the long part: too long is known at once.
	page, err := s.music.events(ctx, id, 0)
	if err != nil {
		return workerapi.Tune{}, err
	}
	seconds := 0.0
	for _, e := range page.Events {
		if e.Event == "audio" {
			seconds = e.End / sampleRate
		}
	}
	if seconds > workerapi.MaxTuneSeconds {
		return workerapi.Tune{}, &noTuneError{fmt.Sprintf("the recording has %.0f seconds, %d is the most", seconds, workerapi.MaxTuneSeconds)}
	}
	if isClosed(left) {
		return workerapi.Tune{}, context.Canceled
	}
	abc, err := s.music.score(ctx, id)
	if err != nil {
		return workerapi.Tune{}, refused(err)
	}
	if !hasNotes(abc) {
		return workerapi.Tune{}, &noTuneError{"no melody in the recording"}
	}
	if n := scoreBytes(abc); n > workerapi.MaxScoreBytes {
		return workerapi.Tune{}, &noTuneError{fmt.Sprintf("the score has %d bytes, %d is the most", n, workerapi.MaxScoreBytes)}
	}
	out := readScore(abc)
	out.Seconds = seconds
	return out, nil
}

// refused tells the service's two final answers about a file from the ones that may pass: 400 says it cannot read the
// file or wrote no score for it, 409 that its transcriber is gone.
func refused(err error) error {
	var up *upstreamError
	if errors.As(err, &up) {
		switch up.status {
		case http.StatusBadRequest:
			return &noTuneError{strings.TrimSpace(up.msg)}
		case http.StatusConflict:
			return errNoTunes
		}
	}
	return err
}

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
