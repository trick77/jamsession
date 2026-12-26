package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// AlignFunc listens to the audio file for the lines of the lyrics file, sung in language, and returns what the
// aligner printed: one JSON object. Its error's text is one line fit for the app. It ends when ctx does.
type AlignFunc func(ctx context.Context, audio, lyrics, language string) ([]byte, error)

const (
	lyricsSuffix = ".lines.txt"

	// alignLimit bounds a download plus a listening that hangs; a listening takes a fraction of the song's length.
	alignLimit = 30 * time.Minute

	// msgLinesWait is logged by a lines request that found another listening under way, before it waits for its turn.
	msgLinesWait = "lines request waits for the listening under way"

	// languageAuto has the aligner find the language out by itself.
	languageAuto = "auto"
)

// languageCode is a language as the aligner takes it ("de", "pt-BR"). Checked: it becomes an argument of a child
// process.
var languageCode = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)

// knownLanguage says whether language is one the aligner takes: a code, or languageAuto.
func knownLanguage(language string) bool {
	return language == languageAuto || languageCode.MatchString(language)
}

// alignError is an aligner that failed or printed what the worker cannot read.
type alignError struct{ msg string }

func (e *alignError) Error() string { return "aligner: " + e.msg }

// Aligner is the AlignFunc that runs the aligner project in dir with the uv binary at uv.
func Aligner(uv, dir string) AlignFunc {
	return func(ctx context.Context, audio, lyrics, language string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, uv, // #nosec G204 G702 -- the configured binary and project, paths made by the worker, a checked language
			"run", "--project", dir, "python", "-m", "align",
			"--audio", audio, "--lyrics", lyrics, "--language", language)
		// uv starts Python as a child of its own and cannot pass a kill on: the whole group is killed. WaitDelay
		// ends the wait even when something else still holds the pipes.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = 5 * time.Second
		var stdout bytes.Buffer
		stderr := &tail{max: 8 << 10}
		cmd.Stdout, cmd.Stderr = &stdout, stderr
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// The aligner's contract: a failure says why in one line on stderr, after its log.
			msg := lastLine(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			return nil, errors.New(msg)
		}
		return stdout.Bytes(), nil
	}
}

// tail keeps the last max bytes written to it: the aligner logs for minutes, only its end says why it failed.
type tail struct {
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.buf) }

// lastLine is the last line of s that says something, cut to a length fit for an error body.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(strings.ToValidUTF8(s, "")), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if r := []rune(line); len(r) > 500 {
		line = string(r[len(r)-500:])
	}
	return line
}

// canAlign says whether the aligner is installed: a location is set and is there right now.
func (s *Server) canAlign() bool {
	if s.cfg.Align == nil || s.cfg.AlignDir == "" {
		return false
	}
	st, err := os.Stat(s.cfg.AlignDir)
	return err == nil && st.IsDir()
}

func (s *Server) lines(w http.ResponseWriter, r *http.Request, id string) {
	if !s.canAlign() {
		httpx.WriteError(w, http.StatusNotImplemented, "no aligner installed on this worker")
		return
	}
	var req workerapi.AlignRequest
	if !httpx.DecodeJSON(w, r, &req, 64<<10) {
		return
	}
	switch {
	case strings.TrimSpace(req.Lyrics) == "":
		httpx.WriteError(w, http.StatusBadRequest, "lyrics are required")
		return
	case !knownLanguage(req.Language):
		httpx.WriteError(w, http.StatusBadRequest, "language must be a code like de, or auto")
		return
	}
	t, err := s.refresh(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if t.Status != workerapi.StatusDone && t.Status != workerapi.StatusStopped {
		httpx.WriteError(w, http.StatusConflict, "take is not finished")
		return
	}

	release, ok := s.turn(w, r, msgLinesWait, "the lines")
	if !ok {
		return
	}
	defer release() // a panic below must not keep the lock

	ctx, cancel := context.WithTimeout(r.Context(), alignLimit)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	started := time.Now()
	out, err := s.align(ctx, id, req)
	// Before the answer: the aligner is gone on every path here, and whoever reads the answer finds the GPU free.
	release()
	var ae *alignError
	switch {
	case err == nil:
		s.log.Info("lines heard", "take", id, "lines", len(out.Lines), "took", time.Since(started).Round(time.Millisecond))
		httpx.WriteJSON(w, http.StatusOK, out)
	case r.Context().Err() != nil:
		// The caller is gone; nobody reads a reply.
	case s.ctx.Err() != nil:
		httpx.WriteError(w, http.StatusServiceUnavailable, "worker is shutting down")
	case errors.Is(err, errNoAudio):
		httpx.WriteError(w, http.StatusConflict, "take has no audio")
	case errors.As(err, &ae):
		s.log.Warn("aligner failed", "take", id, "err", ae.msg)
		httpx.WriteError(w, http.StatusBadGateway, ae.Error())
	default:
		s.fail(w, r, err)
	}
}

// turn waits until no other listening is under way and takes the render lock for this one. When ok is false the request
// is answered, or its caller gone. waits is logged before a wait, what is what the caller has to ask for again.
func (s *Server) turn(w http.ResponseWriter, r *http.Request, waits, what string) (release func(), ok bool) {
	// One at a time: a listening wants the whole GPU.
	select {
	case s.listener <- struct{}{}:
	default:
		s.log.Debug(waits)
		select {
		case s.listener <- struct{}{}:
		case <-r.Context().Done():
			return nil, false
		case <-s.ctx.Done():
			httpx.WriteError(w, http.StatusServiceUnavailable, "worker is shutting down")
			return nil, false
		}
	}

	// The GPU is shared with the takes and the Mac's other tools. Never waited for: a render takes minutes, the
	// app asks again.
	unlock, err := s.listen()
	if err == nil {
		return sync.OnceFunc(func() { unlock(); <-s.listener }), true
	}
	<-s.listener
	switch {
	case errors.Is(err, errLocked):
		httpx.WriteError(w, http.StatusServiceUnavailable, "the Mac is busy with a render: ask for "+what+" again later")
	case errors.Is(err, errClosed):
		httpx.WriteError(w, http.StatusServiceUnavailable, "worker is shutting down")
	default:
		httpx.ServerError(w, r, err, "render lock failed")
	}
	return nil, false
}

// align fetches the take's whole song, runs the aligner on it and reads its answer. Nothing it wrote stays in
// TmpDir. The whole song, not its vocal stem: measured, the line starts differ by 0.06 s at most.
func (s *Server) align(ctx context.Context, id string, req workerapi.AlignRequest) (workerapi.Alignment, error) {
	audio, err := s.songFile(ctx, id)
	if err != nil {
		return workerapi.Alignment{}, err
	}
	defer func() { _ = os.Remove(audio) }() // #nosec G703 -- the temp file made by songFile

	f, err := os.CreateTemp(s.cfg.TmpDir, id+"-*"+lyricsSuffix)
	if err != nil {
		return workerapi.Alignment{}, err
	}
	defer func() { _ = os.Remove(f.Name()) }() // #nosec G703 -- the temp file made above
	_, err = f.WriteString(req.Lyrics)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return workerapi.Alignment{}, err
	}
	// Absolute: the aligner need not run in the worker's directory.
	lyrics, err := filepath.Abs(f.Name())
	if err != nil {
		return workerapi.Alignment{}, err
	}
	if audio, err = filepath.Abs(audio); err != nil {
		return workerapi.Alignment{}, err
	}

	raw, err := s.cfg.Align(ctx, audio, lyrics, req.Language)
	if err != nil {
		if ctx.Err() != nil {
			return workerapi.Alignment{}, ctx.Err()
		}
		msg := lastLine(err.Error())
		if msg == "" {
			msg = "failed without a reason"
		}
		return workerapi.Alignment{}, &alignError{msg: msg}
	}
	return readAlignment(raw)
}

// alignerOutput is version 1 of what the aligner prints.
type alignerOutput struct {
	Version  int     `json:"version"`
	Fidelity float64 `json:"fidelity"`
	Extra    float64 `json:"extra"`
	Lines    []struct {
		Index   int    `json:"index"`
		Text    string `json:"text"`
		Section string `json:"section"`
		Backing bool   `json:"backing"`
		State   string `json:"state"`
		// null for a line that is not sung
		Start *float64 `json:"start"`
		End   *float64 `json:"end"`
	} `json:"lines"`
}

func readAlignment(raw []byte) (workerapi.Alignment, error) {
	var in alignerOutput
	if err := json.Unmarshal(bytes.TrimSpace(raw), &in); err != nil {
		return workerapi.Alignment{}, &alignError{msg: "unreadable answer"}
	}
	if in.Version != 1 {
		return workerapi.Alignment{}, &alignError{msg: "answer of an unknown version"}
	}
	out := workerapi.Alignment{Fidelity: in.Fidelity, Extra: in.Extra, Lines: make([]workerapi.Line, 0, len(in.Lines))}
	for _, l := range in.Lines {
		line := workerapi.Line{Index: l.Index, Text: l.Text, Section: l.Section, Backing: l.Backing, State: l.State}
		switch l.State {
		case workerapi.LineSure, workerapi.LineUnsure, workerapi.LineUnsung:
		default: // a state a later aligner adds: the cautious reading
			line.State = workerapi.LineUnsure
		}
		if l.Start != nil {
			line.Start = *l.Start
		}
		if l.End != nil {
			line.End = *l.End
		}
		out.Lines = append(out.Lines, line)
	}
	return out, nil
}
