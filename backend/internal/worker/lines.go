package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// AlignFunc listens to the audio file for the lines of the lyrics file, sung in language, and returns what the
// aligner printed: one JSON object. Its error's text is one line fit for the app. It ends when ctx does.
type AlignFunc func(ctx context.Context, audio, lyrics, language string) ([]byte, error)

const (
	// stemModel is the separation model asked for, vocalStem the track of it the aligner listens to.
	stemModel = "htdemucs"
	vocalStem = "vocals"

	lyricsSuffix = ".lines.txt"

	// alignLimit bounds a separation plus a listening that hangs; both take a fraction of the song's length.
	alignLimit = 30 * time.Minute

	// msgLinesWait is logged by a lines request that found another one under way, before it waits for its turn.
	msgLinesWait = "lines request waits for the one under way"
)

// languageCode is a language as the aligner takes it ("de", "pt-BR"). Checked: it becomes an argument of a child
// process.
var languageCode = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)

// errNoStem: the service has no vocal track of the take and cannot make one.
var errNoStem = errors.New("no vocal stem")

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
	case !languageCode.MatchString(req.Language):
		httpx.WriteError(w, http.StatusBadRequest, "language must be a code like de")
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

	// One at a time: a separation and a listening each want the whole GPU.
	select {
	case s.aligning <- struct{}{}:
	default:
		s.log.Debug(msgLinesWait)
		select {
		case s.aligning <- struct{}{}:
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			httpx.WriteError(w, http.StatusServiceUnavailable, "worker is shutting down")
			return
		}
	}
	defer func() { <-s.aligning }()

	ctx, cancel := context.WithTimeout(r.Context(), alignLimit)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	started := time.Now()
	out, err := s.align(ctx, id, req)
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

// align fetches the take's voice, runs the aligner on it and reads its answer. Nothing it wrote stays in TmpDir.
func (s *Server) align(ctx context.Context, id string, req workerapi.AlignRequest) (workerapi.Alignment, error) {
	audio, err := s.voice(ctx, id)
	if err != nil {
		return workerapi.Alignment{}, err
	}
	defer func() { _ = os.Remove(audio) }() // #nosec G703 -- the temp file made by voice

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

// voice keeps what the aligner listens to in a file in TmpDir: the take's vocals, or the whole song where the
// service cannot separate them (no model installed, a separation that failed). The caller removes the file.
func (s *Server) voice(ctx context.Context, id string) (string, error) {
	path, err := s.vocals(ctx, id)
	if err == nil {
		return path, nil
	}
	var up *upstreamError
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.As(err, &up) && up.unavailable():
		return "", err // down: the whole song is not to be had either, the app asks again
	case !errors.Is(err, errNoStem) && !errors.As(err, &up):
		return "", err // the worker's own failure (its disk)
	}
	s.log.Warn("no vocal stem: listening to the whole song", "take", id, "err", err)
	return s.songFile(ctx, id)
}

// vocals keeps the take's vocal stem in a file in TmpDir, separating the song first when the service has no
// finished separation of it.
func (s *Server) vocals(ctx context.Context, id string) (string, error) {
	st, err := s.music.stems(ctx, id)
	if err != nil {
		return "", err
	}
	if st.Status != "running" && !st.has(vocalStem) {
		if m, ok := st.Models[stemModel]; !ok || !m.Available {
			return "", fmt.Errorf("%w: the service has no %s model", errNoStem, stemModel)
		}
		if st, err = s.music.separate(ctx, id, stemModel); err != nil {
			return "", err
		}
		s.log.Info("separation started", "take", id, "model", stemModel)
	}
	if st.Status == "running" {
		tick := time.NewTicker(s.cfg.Poll)
		defer tick.Stop()
		for st.Status == "running" {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-tick.C:
			}
			if st, err = s.music.stems(ctx, id); err != nil {
				return "", err
			}
		}
	}
	if !st.has(vocalStem) {
		// failed or cancelled, and no earlier separation to fall back on
		return "", fmt.Errorf("%w: the separation ended %q", errNoStem, st.Status)
	}
	return s.download(ctx, stemPath(id, vocalStem), id+"-*."+vocalStem+flacSuffix)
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
