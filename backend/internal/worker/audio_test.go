package worker

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// leftovers lists what is in the worker's temp directory.
func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestAudio(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete", seed: 1, flac: []byte("0123456789")})
	status, body, header := g.do(http.MethodGet, workerapi.AudioPath(idA), nil)
	if status != 200 || string(body) != "mp3:0123456789" {
		t.Fatalf("got %d %q, want the encoded take", status, body)
	}
	if ct := header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Errorf("Content-Type %q, want audio/mpeg", ct)
	}
	if header.Get("Last-Modified") == "" {
		t.Error("no Last-Modified: the app cannot revalidate")
	}

	// A range, as a player seeking asks for it.
	status, body, header = g.do(http.MethodGet, workerapi.AudioPath(idA), nil, "Range", "bytes=4-7")
	if status != http.StatusPartialContent || string(body) != "0123" || header.Get("Content-Range") != "bytes 4-7/14" {
		t.Errorf("range: got %d %q %q", status, body, header.Get("Content-Range"))
	}

	// Encoded once, fetched from the service once; only the finished MP3 stays.
	if n := g.encodeCount(); n != 1 {
		t.Errorf("%d encodes, want 1", n)
	}
	if n := g.music.count("GET /api/sessions/" + idA + "/flac"); n != 1 {
		t.Errorf("%d downloads, want 1", n)
	}
	if got := leftovers(t, g.tmp); len(got) != 1 || got[0] != idA+".mp3" {
		t.Errorf("temp directory: %v, want only the MP3", got)
	}
}

func TestAudioOfAStoppedTake(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "stopped", seed: 1, flac: []byte("half")})
	if status, body, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil); status != 200 || string(body) != "mp3:half" {
		t.Errorf("got %d %q, want what was recorded", status, body)
	}
}

func TestAudioNotThereYet(t *testing.T) {
	g := newRig(t, nil)
	for i, status := range []string{"queued", "running", "paused", "failed"} {
		id := strings.Repeat(string(rune('1'+i)), 32)
		g.music.add(id, &fakeSong{status: status, seed: 1, flac: []byte("x")})
		if got, raw, _ := g.do(http.MethodGet, workerapi.AudioPath(id), nil); got != http.StatusConflict {
			t.Errorf("%s: got %d %s, want 409", status, got, raw)
		}
	}
	// Stopped before the first audio: the service has nothing to export.
	g.music.add(idA, &fakeSong{status: "stopped", seed: 1})
	if got, raw, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil); got != http.StatusConflict {
		t.Errorf("stopped without audio: got %d %s, want 409", got, raw)
	}
	if n := g.encodeCount(); n != 0 {
		t.Errorf("%d encodes, want none", n)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory: %v, want it empty", got)
	}
}

func TestAudioConcurrentRequestsEncodeOnce(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete", seed: 1, flac: []byte("song")})
	gate := make(chan struct{})
	g.music.mu.Lock()
	g.music.flacGate = gate
	g.music.mu.Unlock()

	const callers = 8
	type result struct {
		status int
		body   string
	}
	results := make(chan result, callers)
	var started atomic.Int32
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			started.Add(1)
			status, body, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil)
			results <- result{status, string(body)}
		})
	}
	// The download is held: the encode is under way and cannot end while the others arrive.
	waittest.For(t, "the download to start", func() bool { return g.music.count("GET /api/sessions/"+idA+"/flac") >= 1 })
	waittest.For(t, "every caller to be on its way", func() bool { return started.Load() == callers })

	// While it encodes, the take says so.
	if tk := g.getTake(idA); tk.Stage != workerapi.StagePolish || tk.Status != workerapi.StatusDone {
		t.Errorf("while encoding: got %+v, want done at stage polish", tk)
	}
	select {
	case r := <-results:
		t.Fatalf("a caller was answered before the encode ended: %+v", r)
	default:
	}

	close(gate)
	for range callers {
		if r := waittest.Recv(t, "a caller's answer", results); r.status != 200 || r.body != "mp3:song" {
			t.Errorf("got %d %q, want the encoded take", r.status, r.body)
		}
	}
	wg.Wait()
	if n := g.encodeCount(); n != 1 {
		t.Errorf("%d encodes, want 1", n)
	}
	if n := g.music.count("GET /api/sessions/" + idA + "/flac"); n != 1 {
		t.Errorf("%d downloads, want 1", n)
	}
	if tk := g.getTake(idA); tk.Stage != "" {
		t.Errorf("after encoding: stage %q, want none", tk.Stage)
	}
}

func TestAudioFailedEncodeLeavesNothing(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	g := newRig(t, func(c *Config, g *rig) {
		c.Encode = func(ctx context.Context, src, dst string) error {
			if broken.Load() {
				// Half a file, as an encoder that dies midway leaves it.
				if err := os.WriteFile(dst, []byte("half"), 0o600); err != nil {
					return err
				}
				return errors.New("encoder died")
			}
			return g.copyEncode(ctx, src, dst)
		}
	})
	g.music.add(idA, &fakeSong{status: "complete", seed: 1, flac: []byte("song")})
	status, raw, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil)
	if status != 500 || errorOf(t, raw) == "" {
		t.Errorf("got %d %s, want 500", status, raw)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory after a failed encode: %v, want it empty", got)
	}

	// Not remembered as a result: the next request encodes again.
	broken.Store(false)
	if status, body, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil); status != 200 || string(body) != "mp3:song" {
		t.Errorf("retry: got %d %q, want the encoded take", status, body)
	}
}

func TestAudioEncoderWritesNothing(t *testing.T) {
	g := newRig(t, func(c *Config, _ *rig) {
		c.Encode = func(context.Context, string, string) error { return nil }
	})
	g.music.add(idA, &fakeSong{status: "complete", seed: 1, flac: []byte("song")})
	if status, raw, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil); status != 500 {
		t.Errorf("got %d %s, want 500", status, raw)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory: %v, want it empty", got)
	}
}

func TestAudioEncodeOutlivesTheFirstCaller(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete", seed: 1, flac: []byte("song")})
	gate := make(chan struct{})
	g.music.mu.Lock()
	g.music.flacGate = gate
	g.music.mu.Unlock()

	ctx, cancel := context.WithCancel(waittest.Context(t))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.http.URL+workerapi.AudioPath(idA), nil)
	if err != nil {
		t.Fatal(err)
	}
	left := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		left <- err
	}()
	waittest.For(t, "the download to start", func() bool { return g.music.count("GET /api/sessions/"+idA+"/flac") >= 1 })
	cancel()
	if err := waittest.Recv(t, "the first caller to leave", left); err == nil {
		t.Fatal("the cancelled request was answered")
	}

	// The encode it began goes on, and serves whoever asks next.
	close(gate)
	if status, body, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil); status != 200 || string(body) != "mp3:song" {
		t.Errorf("second caller: got %d %q, want the encoded take", status, body)
	}
	if n := g.music.count("GET /api/sessions/" + idA + "/flac"); n != 1 {
		t.Errorf("%d downloads, want 1: the first caller's encode was thrown away", n)
	}
}

func TestCloseEndsARunningEncode(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete", seed: 1, flac: []byte("song")})
	g.music.mu.Lock()
	g.music.flacGate = make(chan struct{}) // never opened: only the worker's shutdown ends the download
	g.music.mu.Unlock()

	answered := make(chan int, 1)
	go func() {
		status, _, _ := g.do(http.MethodGet, workerapi.AudioPath(idA), nil)
		answered <- status
	}()
	waittest.For(t, "the download to start", func() bool { return g.music.count("GET /api/sessions/"+idA+"/flac") >= 1 })
	g.srv.Close()
	if status := waittest.Recv(t, "the caller's answer", answered); status != 500 {
		t.Errorf("got %d, want 500", status)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory after shutdown: %v, want it empty", got)
	}
}

// TestFFmpeg runs the real encoder where there is one.
func TestFFmpeg(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg on PATH")
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "in.flac"), filepath.Join(dir, "out.part")
	// Half a second of mono 44.1 kHz with a title: everything the encode must change or drop.
	gen := exec.CommandContext(waittest.Context(t), bin, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i",
		"sine=frequency=440:duration=0.5:sample_rate=44100", "-metadata", "title=SECRET TITLE", "-y", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot make the test tone: %v: %s", err, out)
	}
	if err := FFmpeg(bin)(waittest.Context(t), src, dst); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(dst) // #nosec G304 -- a test's temp file
	if err != nil {
		t.Fatal(err)
	}
	// The file starts with an MPEG frame, not a tag: sync, MPEG-1 Layer III, then 320 kbit/s at 48 kHz.
	if len(raw) < 4 || raw[0] != 0xFF || raw[1]&0xFE != 0xFA || raw[2]&0xFC != 0xE4 {
		t.Errorf("first bytes % X, want an MPEG-1 Layer III header at 320 kbit/s, 48 kHz", raw[:min(4, len(raw))])
	}
	if len(raw) >= 4 && raw[3]>>6 == 3 {
		t.Error("mono output, want stereo")
	}
	if bytes.HasPrefix(raw, []byte("ID3")) {
		t.Error("the MP3 starts with an ID3v2 tag")
	}
	if len(raw) >= 128 && bytes.Equal(raw[len(raw)-128:len(raw)-125], []byte("TAG")) {
		t.Error("the MP3 ends with an ID3v1 tag")
	}
	if bytes.Contains(raw, []byte("SECRET TITLE")) {
		t.Error("the source's title reached the MP3")
	}

	// A source that is no audio: the error names the tool and what it said.
	if err := os.WriteFile(src, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := FFmpeg(bin)(waittest.Context(t), src, dst); err == nil || !strings.Contains(err.Error(), "ffmpeg") {
		t.Errorf("broken source: got %v, want an ffmpeg error", err)
	}
}
