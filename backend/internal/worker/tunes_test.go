package worker

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// sheet is a score in the transcriber's layout: a vocal and an instrumental voice, chord names in the vocal one.
const sheet = `X:1
T:
M:4/4
L:1/16
Q:1/4=120
V: Vocal clef=treble name="Vocal Melody" snm="Vocal"
V: Ins clef=treble name="Ins Melody" snm="Inst."
K:Bb
% verse
V: Vocal
"Bb"B2c2C2c'2^c4E,2F2-|"Eb"F2d4d6z4|
V: Ins
Z|z12z2d2|`

// tuneRig is a rig whose service can transcribe a 30-second upload into sheet.
func tuneRig(t *testing.T, change func(*Config, *rig)) *rig {
	g := newRig(t, change)
	g.music.transcriber, g.music.uploadSeconds, g.music.abc = true, 30, sheet
	return g
}

// postTune sends a recording and reports instead of failing the test: it may run beside the test.
func postTune(ctx context.Context, base string, audio io.Reader) posted {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+workerapi.PathTunes, audio)
	if err != nil {
		return posted{err: err}
	}
	req.Header.Set("Content-Type", "audio/mpeg")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return posted{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	return posted{status: resp.StatusCode, raw: raw, err: err}
}

// tune sends a recording and fails unless the worker answers.
func (g *rig) tune(audio string) posted {
	g.t.Helper()
	got := postTune(waittest.Context(g.t), g.http.URL, strings.NewReader(audio))
	if got.err != nil {
		g.t.Fatal(got.err)
	}
	return got
}

// clean checks that a tunes request left nothing behind, here or at the service.
func (g *rig) clean(name string) {
	g.t.Helper()
	if left, _ := g.music.library(); len(left) != 0 {
		g.t.Errorf("%s: still in the service's library: %v", name, left)
	}
	if got := leftovers(g.t, g.tmp); len(got) != 0 {
		g.t.Errorf("%s: temp directory afterwards: %v, want it empty", name, got)
	}
	if !lockFree(g.lock) {
		g.t.Errorf("%s: the render lock is held afterwards", name)
	}
}

func TestTunes(t *testing.T) {
	g := tuneRig(t, nil)
	got := g.tune("a song")
	if got.status != 200 {
		t.Fatalf("tunes: %d %s", got.status, got.raw)
	}
	want := workerapi.Tune{Score: sheet, BPM: 120, Keyscale: "B♭ major", Beats: 4, Seconds: 30}
	if tune := mustJSON[workerapi.Tune](t, got.raw); tune != want {
		t.Errorf("answer:\n got %+v\nwant %+v", tune, want)
	}
	if want := []upload{{"a song", "audio/mpeg", "tune"}}; !reflect.DeepEqual(g.music.uploads, want) {
		t.Errorf("uploads: got %+v, want %+v", g.music.uploads, want)
	}
	if !reflect.DeepEqual(g.music.deleted, []string{idA}) {
		t.Errorf("deleted at the service: %v, want the upload", g.music.deleted)
	}
	g.clean("answered")
}

func TestTunesRefusals(t *testing.T) {
	say := func(status int, msg string) func() (int, any) {
		return func() (int, any) { return status, map[string]any{"error": msg} }
	}
	for name, c := range map[string]struct {
		change  func(*rig)
		audio   string
		want    int
		uploads int
	}{
		"empty file":       {func(*rig) {}, "", workerapi.StatusNoTune, 0},
		"too many bytes":   {func(g *rig) { g.srv.tuneBytes = 5 }, "a song", workerapi.StatusTuneTooLarge, 0},
		"no transcriber":   {func(g *rig) { g.music.transcriber = false }, "a song", workerapi.StatusNoTunes, 0},
		"service loading":  {func(g *rig) { g.music.info = map[string]any{"readiness": "warming"} }, "a song", 503, 0},
		"service busy":     {func(g *rig) { g.music.info = map[string]any{"readiness": "ready", "busy": true} }, "a song", 503, 0},
		"service down":     {func(g *rig) { g.music.down = 503 }, "a song", 503, 0},
		"service gone":     {func(g *rig) { g.music.srv.Close() }, "a song", 503, 0},
		"not audio":        {func(g *rig) { g.music.uploadReply = say(400, "The file could not be read as audio") }, "a song", workerapi.StatusNoTune, 1},
		"odd upload reply": {func(g *rig) { g.music.uploadReply = say(200, "") }, "a song", 502, 1},
		"too long":         {func(g *rig) { g.music.uploadSeconds = 361 }, "a song", workerapi.StatusNoTune, 1},
		"no score":         {func(g *rig) { g.music.scoreReply = say(400, "SheetSage2 wrote no score: no ABC") }, "a song", workerapi.StatusNoTune, 1},
		"only rests":       {func(g *rig) { g.music.abc = "X:1\nM:4/4\nK:C\nz8|z8|" }, "a song", workerapi.StatusNoTune, 1},
		"transcriber gone": {func(g *rig) { g.music.scoreReply = say(409, "Install SheetSage2 first") }, "a song", workerapi.StatusNoTunes, 1},
		"transcriber died": {func(g *rig) { g.music.scoreReply = say(502, "SheetSage2: out of memory") }, "a song", 502, 1},
		"service unloads":  {func(g *rig) { g.music.scoreReply = say(503, "executor is unavailable") }, "a song", 503, 1},
	} {
		g := tuneRig(t, nil)
		c.change(g)
		got := g.tune(c.audio)
		if got.status != c.want || errorOf(t, got.raw) == "" {
			t.Errorf("%s: got %d %s, want %d with an error", name, got.status, got.raw, c.want)
		}
		if n := len(g.music.uploads); n != c.uploads {
			t.Errorf("%s: %d uploads, want %d", name, n, c.uploads)
		}
		if name == "too long" && g.music.count("POST /api/sessions/"+idA+"/score") != 0 {
			t.Error("too long: it was transcribed all the same")
		}
		g.clean(name)
	}
}

// TestTunesScoreThatFits: a score is taken only when every recording can follow it, in each octave and beside the
// longest text the app sends.
func TestTunesScoreThatFits(t *testing.T) {
	// Low notes: two octaves down each has three bytes instead of one.
	dense := func(notes int) string { return "X:1\nM:4/4\nK:C\n" + strings.Repeat("C", notes) + "|" }
	most := (workerapi.MaxScoreBytes - scoreBytes(dense(0))) / 3

	g := tuneRig(t, nil)
	g.music.abc = dense(most + 1)
	if len(g.music.abc) > workerapi.MaxScoreBytes/2 {
		t.Fatal("the score is too large as it is, not only once moved")
	}
	if got := g.tune("a song"); got.status != workerapi.StatusNoTune || !strings.Contains(errorOf(t, got.raw), "the score has") {
		t.Errorf("too dense: %d %.100s, want %d", got.status, got.raw, workerapi.StatusNoTune)
	}
	g.clean("too dense")

	g.music.abc = dense(most)
	got := g.tune("a song")
	if got.status != 200 {
		t.Fatalf("at the limit: %d %s", got.status, got.raw)
	}
	g.music.nextIDs = []string{idB}
	req := workerapi.RecordRequest{
		// The characters JSON makes the most of.
		Caption: strings.Repeat("&", 600), Lyrics: strings.Repeat("<", workerapi.MaxText-600),
		Seconds: workerapi.MaxTuneSeconds, BPM: 220, Keyscale: "B♭ major", Beats: 4, Language: "deu",
		Score: mustJSON[workerapi.Tune](t, got.raw).Score, Octaves: -workerapi.MaxOctaves,
		Seed: 1<<53 - 1, Count: 8, Key: strings.Repeat("k", 65),
	}
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, req); status != 200 {
		t.Fatalf("a recording after it: %d %s", status, raw)
	}
	sent, err := json.Marshal(g.music.created[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) > workerapi.MaxRequestBytes {
		t.Errorf("the service was sent %d bytes, it takes %d", len(sent), workerapi.MaxRequestBytes)
	}
}

// TestTunesTooLargeWithoutALength: a sender that does not say how much comes is cut off at the limit.
func TestTunesTooLargeWithoutALength(t *testing.T) {
	g := tuneRig(t, nil)
	g.srv.tuneBytes = 5
	// io.MultiReader hides the length from the client.
	got := postTune(waittest.Context(t), g.http.URL, io.MultiReader(strings.NewReader("a song")))
	if got.err != nil || got.status != workerapi.StatusTuneTooLarge || len(g.music.uploads) != 0 {
		t.Errorf("got %d %s %v, want 413 and no upload", got.status, got.raw, got.err)
	}
	g.clean("cut off")
	// Exactly the limit is fine.
	g.srv.tuneBytes = 6
	if got := g.tune("a song"); got.status != 200 {
		t.Errorf("at the limit: %d %s, want 200", got.status, got.raw)
	}
}

func TestTunesLockHeldElsewhere(t *testing.T) {
	g := tuneRig(t, nil)
	release := holdLock(t, g.lock)
	if got := g.tune("a song"); got.status != 503 || len(g.music.uploads) != 0 {
		t.Errorf("got %d %s and %d uploads, want 503 and none", got.status, got.raw, len(g.music.uploads))
	}
	release()
	if got := g.tune("a song"); got.status != 200 {
		t.Errorf("after the release: %d %s, want 200", got.status, got.raw)
	}
}

// sentBody says whether anybody read from it.
type sentBody struct{ read atomic.Bool }

func (b *sentBody) Read(p []byte) (int, error) {
	b.read.Store(true)
	return copy(p, "x"), io.EOF
}

// TestTunesBusyBeforeTheFile: the app asks again every half minute of a render, and the file may have 100 MB.
func TestTunesBusyBeforeTheFile(t *testing.T) {
	for name, busy := range map[string]func(*rig){
		"service busy": func(g *rig) { g.music.info = map[string]any{"readiness": "ready", "busy": true} },
		"own take": func(g *rig) {
			if err := g.srv.hold(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { g.srv.settle(nil) })
		},
	} {
		g := tuneRig(t, nil)
		busy(g)
		body := &sentBody{}
		req, err := http.NewRequestWithContext(waittest.Context(t), http.MethodPost, g.http.URL+workerapi.PathTunes, body)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = 1
		req.Header.Set("Expect", "100-continue")
		// No ExpectContinueTimeout to speak of: the file goes only when the worker asks for it.
		client := &http.Client{Transport: &http.Transport{ExpectContinueTimeout: time.Hour, DisableKeepAlives: true}}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 503 || body.read.Load() {
			t.Errorf("%s: got %d, file sent %v; want 503 before the file", name, resp.StatusCode, body.read.Load())
		}
	}
}

func TestTunesOneAtATimeUnderTheLock(t *testing.T) {
	waits := tell{msg: msgTuneWait, seen: make(chan struct{}, 4)}
	g := tuneRig(t, func(c *Config, _ *rig) { c.Log = slog.New(waits) })
	open := g.music.gateScore()
	ctx := waittest.Context(t)
	results := make(chan posted, 2)
	go func() { results <- postTune(ctx, g.http.URL, strings.NewReader("one")) }()
	waittest.Recv(t, "the first transcription to start", g.music.scoreEntered)
	if lockFree(g.lock) {
		t.Error("the render lock is free during a transcription")
	}
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 503 {
		t.Errorf("record during a transcription: %d %s, want 503", status, raw)
	}
	go func() { results <- postTune(ctx, g.http.URL, strings.NewReader("two")) }()
	waittest.Recv(t, "the second request to wait for its turn", waits.seen)
	if n := g.music.count("POST /api/library/upload"); n != 1 {
		t.Errorf("%d uploads while the first is transcribed, want 1", n)
	}
	open()
	for range 2 {
		if got := waittest.Recv(t, "an answer", results); got.err != nil || got.status != 200 {
			t.Errorf("answer: %d %s %v, want 200", got.status, got.raw, got.err)
		}
	}
	// The second request's temp file goes after its answer.
	waittest.For(t, "the temp files to go", func() bool { return len(leftovers(t, g.tmp)) == 0 })
	g.clean("both answered")
}

// TestTunesCallerGone: the service transcribes on, so the lock stays until it is done, and the upload still goes.
func TestTunesCallerGone(t *testing.T) {
	g := tuneRig(t, nil)
	open := g.music.gateScore()
	ctx, cancel := context.WithCancel(waittest.Context(t))
	result := make(chan posted, 1)
	go func() { result <- postTune(ctx, g.http.URL, strings.NewReader("a song")) }()
	waittest.Recv(t, "the transcription to start", g.music.scoreEntered)
	cancel()
	if got := waittest.Recv(t, "the request to end", result); got.err == nil {
		t.Fatalf("the cancelled request was answered: %d", got.status)
	}
	if left, deleted := g.music.library(); len(left) != 1 || deleted != 0 || lockFree(g.lock) {
		t.Errorf("while the service transcribes: library %v, %d deleted, lock free %v; want the song there and the lock held",
			left, deleted, lockFree(g.lock))
	}
	open()
	waittest.For(t, "the upload to be deleted", func() bool { _, n := g.music.library(); return n == 1 })
	waittest.For(t, "the lock to be free", func() bool { return lockFree(g.lock) })
	waittest.For(t, "the temp file to go", func() bool { return len(leftovers(t, g.tmp)) == 0 })
}

func TestCloseEndsATranscriptionAndRemovesTheUpload(t *testing.T) {
	g := tuneRig(t, nil)
	g.music.gateScore()
	result := make(chan posted, 1)
	go func() { result <- postTune(waittest.Context(t), g.http.URL, strings.NewReader("a song")) }()
	waittest.Recv(t, "the transcription to start", g.music.scoreEntered)
	g.srv.Close()
	// Close returns only once the upload is gone and the lock with it.
	if left, deleted := g.music.library(); len(left) != 0 || deleted != 1 || !lockFree(g.lock) {
		t.Errorf("after Close: library %v, %d deleted, lock free %v; want it empty, one, and free", left, deleted, lockFree(g.lock))
	}
	if got := waittest.Recv(t, "the answer", result); got.err != nil || got.status != 503 {
		t.Errorf("got %d %s %v, want 503", got.status, got.raw, got.err)
	}
}

func TestInfoTunes(t *testing.T) {
	g := newRig(t, nil)
	info := func() workerapi.Info {
		t.Helper()
		_, raw, _ := g.do(http.MethodGet, workerapi.PathInfo, nil)
		return mustJSON[workerapi.Info](t, raw)
	}
	asked := func() bool { // the service's answer is in
		g.srv.mu.Lock()
		defer g.srv.mu.Unlock()
		return !g.srv.tunesAt.IsZero() && !g.srv.tunesAsking
	}
	age := func(d time.Duration) {
		g.srv.mu.Lock()
		g.srv.tunesAt = g.srv.tunesAt.Add(-d)
		g.srv.mu.Unlock()
	}
	if info().Tunes {
		t.Error("tunes before the service was asked")
	}
	waittest.For(t, "the service to be asked", asked)
	if info().Tunes {
		t.Error("tunes without a transcriber")
	}
	if n := g.music.count("GET /api/cover"); n != 1 {
		t.Errorf("asked %d times, want once: the answer is kept", n)
	}

	// Installed meanwhile: found once the answer is old.
	g.music.mu.Lock()
	g.music.transcriber = true
	g.music.mu.Unlock()
	age(2 * tunesKeepAbsent)
	waittest.For(t, "tunes to be offered", func() bool { return info().Tunes })
	// A yes is kept longer than a no.
	age(2 * tunesKeepAbsent)
	info()
	if n := g.music.count("GET /api/cover"); n != 2 {
		t.Errorf("asked %d times, want twice", n)
	}

	g.music.srv.Close()
	if info().Tunes {
		t.Error("tunes while the service is down")
	}
}

func TestRecordFollowsAScore(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA}
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{
		Caption: "Jazz trio", Lyrics: "la", Seconds: 400, BPM: 90, Keyscale: "A minor", Beats: 3, Language: "de",
		Score: "M:4/4\nK:C\n\"C\"CDEF|", Octaves: 1,
	})
	if status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	// No tempo, key or metre: they would win over the score's. The octave is in the notes already.
	want := map[string]any{
		"caption": "Jazz trio", "lyrics": "la", "duration": 360.0, "language": "de", "batch": 1.0,
		"score": "M:4/4\nK:C\ncdef|", "yue2_cot": "melody",
	}
	if !reflect.DeepEqual(g.music.created[0], want) {
		t.Errorf("sent to the service:\n got %v\nwant %v", g.music.created[0], want)
	}
	for _, octaves := range []int{-3, 3} {
		req := workerapi.RecordRequest{Caption: "x", Score: "K:C\nC|", Octaves: octaves}
		if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, req); status != 400 {
			t.Errorf("%d octaves: %d %s, want 400", octaves, status, raw)
		}
	}
}

func TestToFollow(t *testing.T) {
	// Only the vocal line moves; headers, comments and the other voice stay, chord names go.
	moved := func(vocal string) string {
		return strings.Replace(sheet, `"Bb"B2c2C2c'2^c4E,2F2-|"Eb"F2d4d6z4|`, vocal, 1)
	}
	for octaves, want := range map[int]string{
		0:  moved(`B2c2C2c'2^c4E,2F2-|F2d4d6z4|`),
		1:  moved(`b2c'2c2c''2^c'4E2f2-|f2d'4d'6z4|`),
		-1: moved(`B,2C2C,2c2^C4E,,2F,2-|F,2D4D6z4|`),
	} {
		if got := toFollow(sheet, octaves); got != want {
			t.Errorf("%d octaves:\n got %s\nwant %s", octaves, got, want)
		}
	}
	for name, c := range map[string]struct{ in, want string }{
		"one line, no voices":      {"K:C\nC|", "K:C\nc|"},
		"voices named inline":      {"K:C\n[V:1]C|[V:2 name=vocal]C|", "K:C\n[V:1]C|[V:2 name=vocal]c|"},
		"music before a voice":     {"V:1\nV:2\nK:C\nC|\nV:2\nC|", "V:1\nV:2\nK:C\nc|\nV:2\nC|"},
		"decorations, annotations": {"K:C\n!fade!\"^Ad\"(3CDE % C\nw: Ade", "K:C\n!fade!\"^Ad\"(3cde % C\nw: Ade"},
		"key change in the line":   {"K:C\nC[K:D]D|", "K:C\nc[K:D]d|"},
	} {
		if got := toFollow(c.in, 1); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestReadScore(t *testing.T) {
	for abc, want := range map[string]workerapi.Tune{
		"M:6/8\nQ:3/8=60\nK:F#m\n": {BPM: 90, Keyscale: "F# minor", Beats: 6},
		"M:3/4\nQ:60.4\nK:D minor": {BPM: 60, Keyscale: "D minor", Beats: 3},
		"K:Ddor\nM:C\n":            {}, // no spelling for these
	} {
		want.Score = abc
		if got := readScore(abc); got != want {
			t.Errorf("%q: got %+v, want %+v", abc, got, want)
		}
	}
}
