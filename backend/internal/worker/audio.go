package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// EncodeFunc writes the FLAC at src as an MP3 to dst: 320 kbit/s CBR, 48 kHz stereo, no tag and no metadata (the
// app tags the file). dst exists and is empty; it may be left in any state on failure.
type EncodeFunc func(ctx context.Context, src, dst string) error

const (
	mp3Suffix = ".mp3"
	// Files under way end like this, so New can tell them from finished MP3s after a crash.
	partSuffix = ".mp3.part"
	flacSuffix = ".flac"

	// keepMP3 is how long an encoded take stays: the app fetches it once, right after the take ends.
	keepMP3 = 24 * time.Hour
	// encodeLimit bounds a download plus an encode that hangs; a ten-minute song takes seconds.
	encodeLimit = 15 * time.Minute
)

// errNoAudio: the service has nothing to export for this take.
var errNoAudio = errors.New("take has no audio")

// encodeCall is one encode under way; everyone who asks for the same take meanwhile waits on it.
type encodeCall struct {
	done chan struct{}
	err  error
}

// FFmpeg is the EncodeFunc that runs the ffmpeg binary at bin.
func FFmpeg(bin string) EncodeFunc {
	return func(ctx context.Context, src, dst string) error {
		cmd := exec.CommandContext(ctx, bin, // #nosec G204 G702 -- the binary resolved at start, paths made by the worker
			"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
			"-i", src,
			"-map", "0:a:0", "-vn",
			// The service's FLAC carries title and cover; none of it may reach the MP3.
			"-map_metadata", "-1", "-map_chapters", "-1",
			"-c:a", "libmp3lame", "-b:a", "320k", "-ar", "48000", "-ac", "2",
			"-id3v2_version", "0", "-write_id3v1", "0",
			// Without it the encoder names its own version in the stream's info frame.
			"-fflags", "+bitexact", "-flags:a", "+bitexact",
			"-f", "mp3", dst)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if len(msg) > 500 {
				msg = msg[len(msg)-500:]
			}
			return fmt.Errorf("ffmpeg: %w: %s", err, msg)
		}
		return nil
	}
}

func (s *Server) audio(w http.ResponseWriter, r *http.Request, id string) {
	t, err := s.refresh(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if t.Status != workerapi.StatusDone && t.Status != workerapi.StatusStopped {
		httpx.WriteError(w, http.StatusConflict, "take is not finished")
		return
	}
	path, err := s.mp3(r.Context(), id)
	if errors.Is(err, errNoAudio) {
		httpx.WriteError(w, http.StatusConflict, "take has no audio")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := os.Open(path) // #nosec G304 G703 -- TmpDir plus a checked take id
	if err != nil {
		httpx.ServerError(w, r, err, "audio not readable")
		return
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		httpx.ServerError(w, r, err, "audio not readable")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func (s *Server) mp3Path(id string) string { return filepath.Join(s.cfg.TmpDir, id+mp3Suffix) }

// encoding says whether id's MP3 is being made right now.
func (s *Server) encoding(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.encodes[id] != nil
}

// mp3 returns the path of id's MP3, encoding it first if it is not there. Concurrent callers share one encode. It
// runs on the server's context: the caller who came first may leave without failing the others.
func (s *Server) mp3(ctx context.Context, id string) (string, error) {
	path := s.mp3Path(id)
	s.mu.Lock()
	c := s.encodes[id]
	if c == nil {
		if _, err := os.Stat(path); err == nil {
			s.mu.Unlock()
			return path, nil
		}
		if s.closed {
			s.mu.Unlock()
			return "", errors.New("worker is shutting down")
		}
		c = &encodeCall{done: make(chan struct{})}
		s.encodes[id] = c
		s.wg.Go(func() {
			err := s.encode(id, path)
			s.mu.Lock()
			c.err = err
			delete(s.encodes, id)
			s.mu.Unlock()
			close(c.done)
		})
	}
	s.mu.Unlock()
	select {
	case <-c.done:
		if c.err != nil {
			return "", c.err
		}
		return path, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// encode fetches id's FLAC and writes the MP3 to path. The MP3 appears under its name only when it is whole: it is
// written beside it and renamed.
func (s *Server) encode(id, path string) error {
	ctx, cancel := context.WithTimeout(s.ctx, encodeLimit)
	defer cancel()
	s.prune()

	src, err := s.songFile(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(src) }() // #nosec G703 -- the temp file made above

	dst, err := os.CreateTemp(s.cfg.TmpDir, id+"-*"+partSuffix)
	if err != nil {
		return err
	}
	_ = dst.Close()
	// Gone already after the rename.
	defer func() { _ = os.Remove(dst.Name()) }() // #nosec G703 -- the temp file made above
	started := time.Now()
	if err := s.cfg.Encode(ctx, src, dst.Name()); err != nil {
		return fmt.Errorf("encode %s: %w", id, err)
	}
	if st, err := os.Stat(dst.Name()); err != nil || st.Size() == 0 { // #nosec G703 -- the temp file made above
		return fmt.Errorf("encode %s: the encoder wrote nothing", id)
	}
	if err := os.Rename(dst.Name(), path); err != nil { // #nosec G703 -- TmpDir plus a checked take id
		return err
	}
	s.log.Info("take encoded", "id", id, "took", time.Since(started).Round(time.Millisecond))
	return nil
}

// songFile keeps id's whole song as a FLAC in TmpDir. The caller removes the file.
func (s *Server) songFile(ctx context.Context, id string) (string, error) {
	path, err := s.download(ctx, flacPath(id), id+"-*"+flacSuffix)
	var up *upstreamError
	if errors.As(err, &up) && up.status == http.StatusBadRequest {
		return "", errNoAudio // the service's answer for a song with no audio yet
	}
	return path, err
}

// download keeps one of the service's audio files in a new file in TmpDir, named after pattern. The caller removes
// the file; after a failure there is none.
func (s *Server) download(ctx context.Context, from, pattern string) (string, error) {
	dst, err := os.CreateTemp(s.cfg.TmpDir, pattern)
	if err != nil {
		return "", err
	}
	body, err := s.music.file(ctx, from)
	if err != nil {
		_ = dst.Close()
		_ = os.Remove(dst.Name()) // #nosec G703 -- the temp file made above
		return "", err
	}
	// Read and written apart, so the two failures stay apart: a full disk here is the worker's own (500), a
	// download that broke off is the service's (502). Neither is "not there right now" (503), which the app
	// would wait out for ever.
	var werr error
	buf := make([]byte, 256<<10)
	for werr == nil && err == nil {
		var n int
		n, err = body.Read(buf)
		if n > 0 {
			_, werr = dst.Write(buf[:n])
		}
	}
	_ = body.Close()
	if cerr := dst.Close(); werr == nil {
		werr = cerr
	}
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case werr != nil:
		err = fmt.Errorf("keep the take's audio: %w", werr)
	case !errors.Is(err, io.EOF):
		err = &upstreamError{status: http.StatusBadGateway, msg: "the download broke off"}
	default:
		return dst.Name(), nil
	}
	_ = os.Remove(dst.Name()) // #nosec G703 -- the temp file made above
	return "", err
}

// prune drops MP3s encoded more than a day ago, so TmpDir does not grow for as long as the worker runs.
func (s *Server) prune() {
	entries, _ := os.ReadDir(s.cfg.TmpDir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), mp3Suffix) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > keepMP3 {
			_ = os.Remove(filepath.Join(s.cfg.TmpDir, e.Name()))
		}
	}
}
