package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// heard is one run of the fake aligner: what it was given, the files read while they were there.
type heard struct {
	audio, lyrics, language string
	absolute                bool
}

// fakeAligner stands in for the child process.
type fakeAligner struct {
	mu     sync.Mutex
	runs   []heard
	out    string
	err    error
	active int
	most   int // the most runs at once
	// gate, when set, holds every run until it closes or its context ends; entered gets a value per run that
	// waits, ended one per run whose context ended first.
	gate    chan struct{}
	entered chan struct{}
	ended   chan struct{}
}

const alignerAnswer = `{"version":1,"language":"de","seconds":119.99,"fidelity":0.93,"extra":0.04,"lines":[]}`

func newFakeAligner() *fakeAligner {
	return &fakeAligner{out: alignerAnswer, entered: make(chan struct{}, 8), ended: make(chan struct{}, 8)}
}

func (a *fakeAligner) run(ctx context.Context, audio, lyrics, language string) ([]byte, error) {
	sound, err := os.ReadFile(audio) // #nosec G304 -- the worker's temp file
	if err != nil {
		return nil, err
	}
	text, err := os.ReadFile(lyrics) // #nosec G304 -- the worker's temp file
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.runs = append(a.runs, heard{
		audio: string(sound), lyrics: string(text), language: language,
		absolute: filepath.IsAbs(audio) && filepath.IsAbs(lyrics),
	})
	a.active++
	a.most = max(a.most, a.active)
	gate, out, fail := a.gate, a.out, a.err
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.active--
		a.mu.Unlock()
	}()
	if gate != nil {
		a.entered <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
			a.ended <- struct{}{}
			return nil, ctx.Err()
		}
	}
	return []byte(out), fail
}

func (a *fakeAligner) heard() []heard {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]heard(nil), a.runs...)
}

// installed is a rig change: the aligner a is installed in a directory that exists.
func (a *fakeAligner) installed(t *testing.T) func(*Config, *rig) {
	dir := t.TempDir()
	return func(c *Config, _ *rig) { c.AlignDir, c.Align = dir, a.run }
}

var linesRequest = workerapi.AlignRequest{Lyrics: "[Verse 1]\nEin Lied\n(ooh)\n", Language: "de"}

func TestLinesUsesTheSeparationThatIsThere(t *testing.T) {
	a := newFakeAligner()
	a.out = `{"version":1,"language":"de","seconds":119.99,"fidelity":0.93,"extra":0.04,"lines":[
		{"index":1,"text":"Ein Lied","section":"Verse 1","backing":false,"state":"sure","start":12.48,"end":16.1,"score":0.81,"heard":"ein lied"},
		{"index":2,"text":"(ooh)","section":"Verse 1","backing":true,"state":"unsung","start":null,"end":null,"score":0,"heard":""},
		{"index":3,"text":"Noch eins","section":"Verse 1","backing":false,"state":"doubtful","start":20,"end":22.5},
		{"index":4,"text":"Und noch eins","section":"","backing":false,"state":"unsure","start":23,"end":25}]}
`
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song"),
		stems: &fakeStems{status: "complete", vocals: []byte("vocal track")}})

	status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest)
	if status != 200 {
		t.Fatalf("lines: %d %s", status, raw)
	}
	want := workerapi.Alignment{Fidelity: 0.93, Extra: 0.04, Lines: []workerapi.Line{
		{Index: 1, Text: "Ein Lied", Section: "Verse 1", State: workerapi.LineSure, Start: 12.48, End: 16.1},
		// No times for a line that is not sung.
		{Index: 2, Text: "(ooh)", Section: "Verse 1", Backing: true, State: workerapi.LineUnsung},
		// A state this worker does not know is not taken for sure.
		{Index: 3, Text: "Noch eins", Section: "Verse 1", State: workerapi.LineUnsure, Start: 20, End: 22.5},
		{Index: 4, Text: "Und noch eins", State: workerapi.LineUnsure, Start: 23, End: 25},
	}}
	if got := mustJSON[workerapi.Alignment](t, raw); !reflect.DeepEqual(got, want) {
		t.Errorf("answer:\n got %+v\nwant %+v", got, want)
	}
	if !bytes.Contains(raw, []byte(`"state":"unsung"}`)) {
		t.Errorf("the unsung line carries times: %s", raw)
	}
	wantRun := heard{audio: "vocal track", lyrics: linesRequest.Lyrics, language: "de", absolute: true}
	if runs := a.heard(); len(runs) != 1 || runs[0] != wantRun {
		t.Errorf("the aligner got %+v, want %+v", runs, wantRun)
	}
	if n := g.music.count("POST /api/sessions/" + idA + "/stems"); n != 0 {
		t.Errorf("%d separations started, want none: there is one", n)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory afterwards: %v, want it empty", got)
	}
	status, raw, _ = g.do(http.MethodGet, workerapi.PathInfo, nil)
	if info := mustJSON[workerapi.Info](t, raw); status != 200 || !info.Lines {
		t.Errorf("info: %d %+v, want lines", status, info)
	}
}

func TestLinesSeparatesFirst(t *testing.T) {
	a := newFakeAligner()
	g := newRig(t, a.installed(t))
	// The separation is done on the third look at it.
	g.music.add(idA, &fakeSong{status: "stopped", flac: []byte("whole song"),
		stems: &fakeStems{vocals: []byte("vocal track"), after: 3}})

	status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest)
	if status != 200 {
		t.Fatalf("lines: %d %s", status, raw)
	}
	if runs := a.heard(); len(runs) != 1 || runs[0].audio != "vocal track" {
		t.Errorf("the aligner got %+v, want the vocal track", runs)
	}
	if n := g.music.count("POST /api/sessions/" + idA + "/stems"); n != 1 {
		t.Errorf("%d separations started, want 1", n)
	}
	// The look that found none, and three at the one under way.
	if n := g.music.count("GET /api/sessions/" + idA + "/stems"); n != 4 {
		t.Errorf("%d looks at the separation, want 4", n)
	}
	if n := g.music.count("GET /api/sessions/" + idA + "/flac"); n != 0 {
		t.Errorf("the whole song fetched %d times, want never", n)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory afterwards: %v, want it empty", got)
	}
}

func TestLinesWaitsForASeparationUnderWay(t *testing.T) {
	a := newFakeAligner()
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "complete",
		stems: &fakeStems{status: "running", vocals: []byte("vocal track"), after: 2}})
	if status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest); status != 200 {
		t.Fatalf("lines: %d %s", status, raw)
	}
	if runs := a.heard(); len(runs) != 1 || runs[0].audio != "vocal track" {
		t.Errorf("the aligner got %+v, want the vocal track", runs)
	}
	if n := g.music.count("POST /api/sessions/" + idA + "/stems"); n != 0 {
		t.Errorf("%d separations started beside the one under way, want none", n)
	}
}

func TestLinesFallsBackToTheWholeSong(t *testing.T) {
	for name, stems := range map[string]*fakeStems{
		"no model":          nil,
		"separation failed": {after: 2, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := newFakeAligner()
			g := newRig(t, a.installed(t))
			g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song"), stems: stems})
			status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest)
			if status != 200 {
				t.Fatalf("lines: %d %s", status, raw)
			}
			if runs := a.heard(); len(runs) != 1 || runs[0].audio != "whole song" {
				t.Errorf("the aligner got %+v, want the whole song", runs)
			}
			wantStarts := 0
			if stems != nil {
				wantStarts = 1
			}
			if n := g.music.count("POST /api/sessions/" + idA + "/stems"); n != wantStarts {
				t.Errorf("%d separations started, want %d", n, wantStarts)
			}
			if got := leftovers(t, g.tmp); len(got) != 0 {
				t.Errorf("temp directory afterwards: %v, want it empty", got)
			}
		})
	}

	// Nothing to listen to at all.
	a := newFakeAligner()
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "stopped"})
	status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest)
	if status != http.StatusConflict || len(a.heard()) != 0 {
		t.Errorf("no audio: got %d %s, want 409 and no run", status, raw)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory afterwards: %v, want it empty", got)
	}
}

func TestLinesWithoutAnAligner(t *testing.T) {
	a := newFakeAligner()
	gone := filepath.Join(t.TempDir(), "align")
	for name, change := range map[string]func(*Config, *rig){
		"not configured":      nil,
		"directory not there": func(c *Config, _ *rig) { c.AlignDir, c.Align = gone, a.run },
		"nothing to run it":   func(c *Config, _ *rig) { c.AlignDir = filepath.Dir(gone) },
	} {
		g := newRig(t, change)
		g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song")})
		status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest)
		if status != http.StatusNotImplemented {
			t.Errorf("%s: got %d %s, want 501", name, status, raw)
		}
		_, raw, _ = g.do(http.MethodGet, workerapi.PathInfo, nil)
		if info := mustJSON[workerapi.Info](t, raw); info.Lines {
			t.Errorf("%s: info says the worker can listen for lines", name)
		}
		if n := g.music.count("GET /api/sessions/" + idA + "/stems"); n != 0 {
			t.Errorf("%s: the service was asked for stems", name)
		}
	}
	if len(a.heard()) != 0 {
		t.Error("the aligner ran")
	}
}

func TestLinesAlignerFails(t *testing.T) {
	a := newFakeAligner()
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song")})
	for name, c := range map[string]struct {
		out  string
		err  error
		want string
	}{
		"child failed":    {err: errors.New("loading model\nno voice in the audio"), want: "aligner: no voice in the audio"},
		"no json":         {out: "Resolved 41 packages", want: "aligner: unreadable answer"},
		"another version": {out: `{"version":2,"lines":[]}`, want: "aligner: answer of an unknown version"},
	} {
		a.mu.Lock()
		a.out, a.err = c.out, c.err
		a.mu.Unlock()
		status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest)
		if status != http.StatusBadGateway || errorOf(t, raw) != c.want {
			t.Errorf("%s: got %d %s, want 502 %q", name, status, raw, c.want)
		}
		if got := leftovers(t, g.tmp); len(got) != 0 {
			t.Errorf("%s: temp directory afterwards: %v, want it empty", name, got)
		}
	}
}

func TestLinesRefusals(t *testing.T) {
	a := newFakeAligner()
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song")})
	g.music.add(idB, &fakeSong{status: "running"})
	for name, c := range map[string]struct {
		id   string
		req  workerapi.AlignRequest
		want int
	}{
		"no lyrics":         {idA, workerapi.AlignRequest{Lyrics: " \n", Language: "de"}, 400},
		"no language":       {idA, workerapi.AlignRequest{Lyrics: "x"}, 400},
		"language no code":  {idA, workerapi.AlignRequest{Lyrics: "x", Language: "--help"}, 400},
		"take still runs":   {idB, linesRequest, 409},
		"take unknown":      {idC, linesRequest, 404},
		"id of another art": {"../../etc", linesRequest, 404},
	} {
		if status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(c.id), c.req); status != c.want {
			t.Errorf("%s: got %d %s, want %d", name, status, raw, c.want)
		}
	}
	// The service loads its models: the app asks again.
	g.music.mu.Lock()
	g.music.down = 503
	g.music.mu.Unlock()
	if status, raw, _ := g.do(http.MethodPost, workerapi.LinesPath(idA), linesRequest); status != http.StatusServiceUnavailable {
		t.Errorf("service loading: got %d %s, want 503", status, raw)
	}
	if len(a.heard()) != 0 {
		t.Error("the aligner ran")
	}
}

// TestLinesServiceGoesAwayMidWay: a service that goes down while it separates is "ask again", not a reason to
// listen to the whole song, which is not to be had either.
func TestLinesServiceGoesAwayMidWay(t *testing.T) {
	a := newFakeAligner()
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song"), stems: &fakeStems{after: 1 << 30}})
	ctx := waittest.Context(t)
	result := make(chan posted, 1)
	go func() { result <- postLines(ctx, g.http.URL, idA) }()
	key := "GET /api/sessions/" + idA + "/stems"
	waittest.For(t, "the worker to look at the separation under way", func() bool { return g.music.count(key) >= 2 })
	g.music.mu.Lock()
	g.music.down = 503
	g.music.mu.Unlock()
	if got := waittest.Recv(t, "the answer", result); got.err != nil || got.status != http.StatusServiceUnavailable {
		t.Errorf("got %d %s %v, want 503", got.status, got.raw, got.err)
	}
	if len(a.heard()) != 0 {
		t.Error("the aligner ran")
	}
}

// postLines sends a lines request from a goroutine of its own.
func postLines(ctx context.Context, base, id string) posted {
	raw, err := json.Marshal(linesRequest)
	if err != nil {
		return posted{err: err}
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, base+workerapi.LinesPath(id), bytes.NewReader(raw))
	if err != nil {
		return posted{err: err}
	}
	resp, err := http.DefaultClient.Do(hr)
	if err != nil {
		return posted{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return posted{status: resp.StatusCode, raw: body, err: err}
}

func TestLinesOneAtATime(t *testing.T) {
	waits := tell{msg: msgLinesWait, seen: make(chan struct{}, 4)}
	a := newFakeAligner()
	gate := make(chan struct{})
	a.gate = gate
	open := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(open)
	install := a.installed(t)
	g := newRig(t, func(c *Config, r *rig) {
		install(c, r)
		c.Log = slog.New(waits)
	})
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("song a")})
	g.music.add(idB, &fakeSong{status: "complete", flac: []byte("song b")})
	ctx := waittest.Context(t)
	results := make(chan posted, 2)

	go func() { results <- postLines(ctx, g.http.URL, idA) }()
	waittest.Recv(t, "the aligner to start on the first take", a.entered)
	go func() { results <- postLines(ctx, g.http.URL, idB) }()
	waittest.Recv(t, "the second request to wait for its turn", waits.seen)
	// The second has not even fetched its audio: nothing of it is on the disk or in the service's way.
	if n := g.music.count("GET /api/sessions/" + idB + "/stems"); n != 0 {
		t.Errorf("the waiting request asked for stems %d times, want not yet", n)
	}
	open()

	for range 2 {
		if got := waittest.Recv(t, "an answer", results); got.err != nil || got.status != 200 {
			t.Errorf("answer: %d %s %v, want 200", got.status, got.raw, got.err)
		}
	}
	a.mu.Lock()
	runs, most := len(a.runs), a.most
	a.mu.Unlock()
	if runs != 2 || most != 1 {
		t.Errorf("%d runs, %d at once; want 2, one at a time", runs, most)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory afterwards: %v, want it empty", got)
	}
}

func TestLinesWaitingRequestGivesUp(t *testing.T) {
	waits := tell{msg: msgLinesWait, seen: make(chan struct{}, 4)}
	a := newFakeAligner()
	gate := make(chan struct{})
	a.gate = gate
	open := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(open)
	install := a.installed(t)
	g := newRig(t, func(c *Config, r *rig) {
		install(c, r)
		c.Log = slog.New(waits)
	})
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("song a")})
	ctx := waittest.Context(t)
	first := make(chan posted, 1)
	go func() { first <- postLines(ctx, g.http.URL, idA) }()
	waittest.Recv(t, "the aligner to start", a.entered)

	second, cancel := context.WithCancel(ctx)
	gone := make(chan posted, 1)
	go func() { gone <- postLines(second, g.http.URL, idA) }()
	waittest.Recv(t, "the second request to wait for its turn", waits.seen)
	cancel()
	if got := waittest.Recv(t, "the second request to end", gone); !errors.Is(got.err, context.Canceled) {
		t.Errorf("second request: %d %v, want it cancelled", got.status, got.err)
	}
	open()
	if got := waittest.Recv(t, "the first answer", first); got.err != nil || got.status != 200 {
		t.Errorf("first request: %d %s %v, want 200", got.status, got.raw, got.err)
	}
	// The one that left took no turn: the slot is free for the next.
	if got := postLines(ctx, g.http.URL, idA); got.err != nil || got.status != 200 {
		t.Errorf("next request: %d %s %v, want 200", got.status, got.raw, got.err)
	}
	if n := len(a.heard()); n != 2 {
		t.Errorf("%d runs, want 2", n)
	}
}

func TestLinesCallerGoneEndsTheAligner(t *testing.T) {
	a := newFakeAligner()
	a.gate = make(chan struct{}) // never opened: only the context ends a run
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song")})
	ctx, cancel := context.WithCancel(waittest.Context(t))
	result := make(chan posted, 1)
	go func() { result <- postLines(ctx, g.http.URL, idA) }()
	waittest.Recv(t, "the aligner to start", a.entered)
	if got := leftovers(t, g.tmp); len(got) != 2 {
		t.Errorf("temp directory while the aligner runs: %v, want the audio and the lyrics", got)
	}
	cancel()
	waittest.Recv(t, "the aligner's context to end", a.ended)
	waittest.Recv(t, "the request to end", result)
	waittest.For(t, "the temp files to go", func() bool { return len(leftovers(t, g.tmp)) == 0 })
	// And the slot is free again.
	a.mu.Lock()
	a.gate = nil
	a.mu.Unlock()
	if got := postLines(waittest.Context(t), g.http.URL, idA); got.err != nil || got.status != 200 {
		t.Errorf("next request: %d %s %v, want 200", got.status, got.raw, got.err)
	}
}

func TestCloseEndsARunningAligner(t *testing.T) {
	a := newFakeAligner()
	a.gate = make(chan struct{})
	g := newRig(t, a.installed(t))
	g.music.add(idA, &fakeSong{status: "complete", flac: []byte("whole song")})
	result := make(chan posted, 1)
	go func() { result <- postLines(waittest.Context(t), g.http.URL, idA) }()
	waittest.Recv(t, "the aligner to start", a.entered)
	g.srv.Close()
	waittest.Recv(t, "the aligner's context to end", a.ended)
	if got := waittest.Recv(t, "the answer", result); got.err != nil || got.status != http.StatusServiceUnavailable {
		t.Errorf("got %d %s %v, want 503", got.status, got.raw, got.err)
	}
	if got := leftovers(t, g.tmp); len(got) != 0 {
		t.Errorf("temp directory after shutdown: %v, want it empty", got)
	}
}

// script writes an executable that stands in for uv.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "uv")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil { // #nosec G306 -- must be executable
		t.Fatal(err)
	}
	return path
}

// TestAligner runs the real AlignFunc on a shell script in uv's place.
func TestAligner(t *testing.T) {
	ctx := waittest.Context(t)

	// What it prints is the answer; its log on stderr is not.
	uv := script(t, `echo "loading model" >&2; printf '%s\n' "$@"`)
	out, err := Aligner(uv, "/opt/align")(ctx, "/tmp/a.flac", "/tmp/a.txt", "de")
	want := "run\n--project\n/opt/align\npython\n-m\nalign\n--audio\n/tmp/a.flac\n--lyrics\n/tmp/a.txt\n--language\nde\n"
	if err != nil || string(out) != want {
		t.Errorf("got %q %v, want the arguments %q", out, err, want)
	}

	// A failure is its last line on stderr.
	uv = script(t, `echo '{"half":'; echo "loading model" >&2; echo "no voice in the audio" >&2; echo >&2; exit 3`)
	if out, err := Aligner(uv, "/opt/align")(ctx, "a", "b", "de"); err == nil || err.Error() != "no voice in the audio" || out != nil {
		t.Errorf("failing child: got %q %v, want its last line as the error", out, err)
	}
	// One that says nothing still fails with a reason.
	uv = script(t, `exit 4`)
	if _, err := Aligner(uv, "/opt/align")(ctx, "a", "b", "de"); err == nil || !strings.Contains(err.Error(), "exit status 4") {
		t.Errorf("silent failing child: got %v, want its exit status", err)
	}
	// No such binary.
	if _, err := Aligner(filepath.Join(t.TempDir(), "uv"), "/opt/align")(ctx, "a", "b", "de"); err == nil {
		t.Error("missing binary: no error")
	}
}

// TestAlignerKilledWithItsChildren: uv runs Python as a child of its own; ending the context must end both.
func TestAlignerKilledWithItsChildren(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	// The grandchild holds the pipes open, as Python does; the pid appears under its name only when it is whole.
	uv := script(t, `sleep 600 &
echo $! > "`+pidFile+`.part" && mv "`+pidFile+`.part" "`+pidFile+`"
wait`)
	ctx, cancel := context.WithCancel(waittest.Context(t))
	done := make(chan error, 1)
	go func() {
		_, err := Aligner(uv, "/opt/align")(ctx, "a", "b", "de")
		done <- err
	}()
	var pid int
	waittest.For(t, "the child to start its own child", func() bool {
		raw, err := os.ReadFile(pidFile) // #nosec G304 -- a test's temp file
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil
	})
	cancel()
	if err := waittest.Recv(t, "the aligner to return", done); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want the context's end", err)
	}
	waittest.For(t, "the child's child to be gone", func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	})
}
