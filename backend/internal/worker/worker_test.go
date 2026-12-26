package worker

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

func TestNewRefusesAnIncompleteConfig(t *testing.T) {
	full := Config{MusicURL: "http://127.0.0.1:1", TmpDir: t.TempDir(), LockPath: "x", Encode: FFmpeg("ffmpeg")}
	for name, strip := range map[string]func(*Config){
		"music":  func(c *Config) { c.MusicURL = "" },
		"tmp":    func(c *Config) { c.TmpDir = "" },
		"lock":   func(c *Config) { c.LockPath = "" },
		"encode": func(c *Config) { c.Encode = nil },
	} {
		cfg := full
		strip(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s missing: New accepted it", name)
		}
	}
	// A file where the temp directory should be.
	cfg := full
	cfg.TmpDir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(cfg.TmpDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(cfg); err == nil {
		t.Error("temp directory is a file: New accepted it")
	}
}

func TestNewClearsLeftoversAndOldMP3s(t *testing.T) {
	tmp := t.TempDir()
	write := func(name string, age time.Duration) string {
		p := filepath.Join(tmp, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
		return p
	}
	part := write(idA+"-1.mp3.part", 0)
	flac := write(idA+"-1.flac", 0)
	tune := write("1.tune", 0)
	old := write(idB+".mp3", 2*keepMP3)
	fresh := write(idC+".mp3", 0)
	srv, err := New(Config{MusicURL: "http://127.0.0.1:1", TmpDir: tmp, LockPath: filepath.Join(tmp, "l"), Encode: FFmpeg("x")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for _, gone := range []string{part, flac, tune, old} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("%s survived", filepath.Base(gone))
		}
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a fresh MP3 was removed: %v", err)
	}
}

func TestInfo(t *testing.T) {
	g := newRig(t, nil)
	get := func() workerapi.Info {
		t.Helper()
		status, raw, _ := g.do(http.MethodGet, workerapi.PathInfo, nil)
		if status != 200 {
			t.Fatalf("info: %d %s", status, raw)
		}
		return mustJSON[workerapi.Info](t, raw)
	}

	if got, want := get(), (workerapi.Info{Name: "mac", Version: "1.2.3", Ready: true, Model: "yue2"}); got != want {
		t.Errorf("ready service: got %+v, want %+v", got, want)
	}

	// A service that does not name its model in /api/info: the one it was started with.
	g.music.mu.Lock()
	g.music.info = map[string]any{"readiness": "warming", "busy": true}
	g.music.mu.Unlock()
	if got, want := get(), (workerapi.Info{Name: "mac", Version: "1.2.3", Busy: true, Model: "flash"}); got != want {
		t.Errorf("warming service: got %+v, want %+v", got, want)
	}

	// Nothing names the model.
	g.music.mu.Lock()
	g.music.info = map[string]any{"readiness": "ready", "busy": false}
	g.music.config = map[string]any{"models": "/some/where"}
	g.music.mu.Unlock()
	if got := get(); got.Model != "" || !got.Ready {
		t.Errorf("no model named: got %+v", got)
	}

	// Another tool renders: asking for the state must not touch its lock. A second holder trying it right after
	// still gets refused by the first only, which proves the state call left nothing held.
	release := holdLock(t, g.lock)
	if got := get(); got.Busy {
		t.Errorf("lock held elsewhere: got %+v, want not busy (only the worker's own hold counts)", got)
	}
	release()
	holdLock(t, g.lock)()

	// The service is down: the worker still answers.
	g.music.srv.Close()
	if got, want := get(), (workerapi.Info{Name: "mac", Version: "1.2.3"}); got != want {
		t.Errorf("service down: got %+v, want %+v", got, want)
	}
}

func TestRecord(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA, idB, idC}
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{
		Caption: "Warm jazz piano", Lyrics: "[Verse]\nla", Seconds: 90, BPM: 118, Keyscale: "A minor", Beats: 3,
		Language: "de", Seed: 42, Count: 3,
	})
	if status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	got := mustJSON[workerapi.RecordResponse](t, raw)
	want := workerapi.RecordResponse{Takes: []workerapi.Take{
		{ID: idA, Status: workerapi.StatusRunning, Seed: 42},
		{ID: idB, Status: workerapi.StatusQueued, Seed: 43},
		{ID: idC, Status: workerapi.StatusQueued, Seed: 44},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("reply: got %+v, want %+v", got, want)
	}
	sent := g.music.created[0]
	wantSent := map[string]any{
		"caption": "Warm jazz piano", "lyrics": "[Verse]\nla", "duration": 90.0, "bpm": 118.0, "keyscale": "A minor",
		"timesignature": 3.0, "language": "de", "seed": 42.0, "batch": 3.0,
	}
	if !reflect.DeepEqual(sent, wantSent) {
		t.Errorf("sent to the service: got %v, want %v", sent, wantSent)
	}
	// The seed of a take the worker started needs no second look at the service.
	if tk := g.getTake(idB); tk.Seed != 43 {
		t.Errorf("take B seed: got %d, want 43", tk.Seed)
	}
}

func TestRecordSaysValuesInWordsWhenTheModelWantsThem(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA}
	// The first request carries values and is refused the way YuE2 refuses them; the second goes through.
	refusals := 1
	g.music.createReply = func() (int, any) {
		if refusals == 0 {
			return 200, map[string]any{"id": idA, "status": "running", "options": map[string]any{"seed": 7}, "batch": []string{idA}}
		}
		refusals--
		return 400, map[string]any{"error": "For native YuE2, include tempo, key and meter in the description"}
	}
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{
		Caption: "Slow folk ballad.", BPM: 84, Keyscale: "A minor", Beats: 4, Seconds: 40,
	})
	if status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	if n := len(g.music.created); n != 2 {
		t.Fatalf("requests to the service: got %d, want 2", n)
	}
	want := map[string]any{"caption": "Slow folk ballad, 84 BPM, in A minor, 4/4 time.", "duration": 40.0, "batch": 1.0}
	if !reflect.DeepEqual(g.music.created[1], want) {
		t.Errorf("second request: got %v, want %v", g.music.created[1], want)
	}
}

func TestInWordsKeepsTheServicesLimit(t *testing.T) {
	lyrics := strings.Repeat("la ", 1166) + "la" // 3500 characters
	caption := strings.Repeat("warm folk ballad, ", 40)
	caption = caption[:textLimit-len(lyrics)] // fitted exactly, as the app does
	got := inWords(newSong{Caption: caption, Lyrics: lyrics, BPM: 96, Keyscale: "F# minor", Timesignature: 4})
	if n := len([]rune(got.Caption)) + len([]rune(got.Lyrics)); n > textLimit {
		t.Errorf("description and lyrics: %d characters, limit %d", n, textLimit)
	}
	if !strings.HasSuffix(got.Caption, ", 96 BPM, in F# minor, 4/4 time.") || got.Lyrics != lyrics {
		t.Errorf("caption ends %q; lyrics changed: %v", got.Caption[max(0, len(got.Caption)-50):], got.Lyrics != lyrics)
	}
	if strings.Contains(got.Caption, " ,") || strings.Contains(got.Caption, ",,") {
		t.Errorf("cut left a broken join: %q", got.Caption[max(0, len(got.Caption)-70):])
	}
}

func TestRecordLeavesZeroValuesToTheModel(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA}
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "Lo-fi"})
	if status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	// Count 0 means one take; everything else unset stays out of the request.
	if want := map[string]any{"caption": "Lo-fi", "batch": 1.0}; !reflect.DeepEqual(g.music.created[0], want) {
		t.Errorf("sent to the service: got %v, want %v", g.music.created[0], want)
	}
	got := mustJSON[workerapi.RecordResponse](t, raw)
	if len(got.Takes) != 1 || got.Takes[0].ID != idA || got.Takes[0].Seed != 1000 {
		t.Errorf("reply: got %+v, want one take with the drawn seed 1000", got)
	}
}

func TestRecordRefusesBadRequests(t *testing.T) {
	g := newRig(t, nil)
	for name, req := range map[string]any{
		"no caption":    workerapi.RecordRequest{Lyrics: "la"},
		"blank caption": workerapi.RecordRequest{Caption: "  "},
		"count 9":       workerapi.RecordRequest{Caption: "x", Count: 9},
		"count -1":      workerapi.RecordRequest{Caption: "x", Count: -1},
		"negative bpm":  workerapi.RecordRequest{Caption: "x", BPM: -1},
		"not an object": "caption",
	} {
		status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, req)
		if status != 400 || errorOf(t, raw) == "" {
			t.Errorf("%s: got %d %s, want 400 with an error", name, status, raw)
		}
	}
	if n := len(g.music.created); n != 0 {
		t.Errorf("the service got %d requests, want none", n)
	}
	if !lockFree(g.lock) {
		t.Error("a refused request left the render lock held")
	}
}

func TestRecordPassesTheServicesAnswerOn(t *testing.T) {
	for name, tc := range map[string]struct {
		status     int
		body       any
		wantStatus int
		wantError  string
	}{
		"loading":       {503, map[string]any{"error": "models are loading"}, 503, "music service not ready: models are loading"},
		"bad request":   {400, map[string]any{"error": "duration must be 1 to 360"}, 400, "duration must be 1 to 360"},
		"model crashed": {502, map[string]any{"error": "model process failed"}, 502, "music service: model process failed"},
		"not json":      {500, "<html>", 502, "music service: Internal Server Error"},
		"broken reply":  {200, "<html>", 502, "music service: unreadable reply"},
		"odd id":        {200, map[string]any{"id": "../x", "status": "running"}, 502, "music service: unreadable reply"},
	} {
		g := newRig(t, nil)
		g.music.createReply = func() (int, any) { return tc.status, tc.body }
		status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"})
		if status != tc.wantStatus || errorOf(t, raw) != tc.wantError {
			t.Errorf("%s: got %d %q, want %d %q", name, status, errorOf(t, raw), tc.wantStatus, tc.wantError)
		}
		// Nothing started: the lock must not stay behind.
		if !lockFree(g.lock) {
			t.Errorf("%s: the render lock stayed held", name)
		}
	}
}

func TestRecordServiceUnreachable(t *testing.T) {
	g := newRig(t, nil)
	g.music.srv.Close()
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"})
	if status != 503 {
		t.Errorf("got %d %s, want 503", status, raw)
	}
	if !lockFree(g.lock) {
		t.Error("the render lock stayed held")
	}
}

func TestRecordSingleSongWithoutBatch(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "queued", seed: 7})
	g.music.createReply = func() (int, any) {
		return 200, map[string]any{"id": idA, "status": "queued", "options": map[string]any{"seed": 7}}
	}
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"})
	got := mustJSON[workerapi.RecordResponse](t, raw)
	want := []workerapi.Take{{ID: idA, Status: workerapi.StatusQueued, Seed: 7}}
	if status != 200 || !reflect.DeepEqual(got.Takes, want) {
		t.Errorf("got %d %+v, want %+v", status, got.Takes, want)
	}
}

func TestTakeStatusMapping(t *testing.T) {
	for service, want := range map[string]string{
		"created":  workerapi.StatusQueued,
		"queued":   workerapi.StatusQueued,
		"running":  workerapi.StatusRunning,
		"pausing":  workerapi.StatusRunning,
		"paused":   workerapi.StatusRunning,
		"complete": workerapi.StatusDone,
		"stopped":  workerapi.StatusStopped,
		"failed":   workerapi.StatusFailed,
		"novel":    workerapi.StatusRunning,
	} {
		g := newRig(t, nil)
		g.music.add(idA, &fakeSong{status: service, seed: 5})
		got := g.getTake(idA)
		if got.Status != want || got.Seed != 5 || got.ID != idA {
			t.Errorf("%s: got %+v, want status %s, seed 5", service, got, want)
		}
	}
}

func TestTakeFollowsTheEvents(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "queued", seed: 9})
	if got := g.getTake(idA); got.Stage != "" || got.Plan != nil {
		t.Errorf("queued: got %+v, want no stage and no plan", got)
	}

	g.music.update(idA, func(s *fakeSong) {
		s.status = "running"
		s.events = append(s.events,
			ev(1, "status", map[string]any{"status": "running", "seed": 9}),
			ev(2, "lm_progress", map[string]any{"stage": "plan", "tokens": 12}),
			ev(3, "something new", nil))
	})
	if got := g.getTake(idA); got.Stage != workerapi.StagePlan || got.Fraction != 0 || got.Plan != nil {
		t.Errorf("planning: got %+v, want stage plan, no fraction, no plan", got)
	}

	g.music.update(idA, func(s *fakeSong) {
		s.events = append(s.events,
			ev(4, "metadata", map[string]any{"metadata": map[string]any{
				"bpm": 118, "keyscale": "A major", "timesignature": "4", "duration": 150.5, "language": "en",
				"caption": "Synth pop"}}),
			ev(5, "stage_end", map[string]any{"stage": "plan"}),
			ev(6, "lm_progress", map[string]any{"stage": "abc", "tokens": 3}))
	})
	got := g.getTake(idA)
	wantPlan := workerapi.Plan{BPM: 118, Keyscale: "A major", Beats: 4, Seconds: 150.5, Language: "en", Caption: "Synth pop"}
	if got.Plan == nil || *got.Plan != wantPlan || got.Stage != workerapi.StagePlan {
		t.Errorf("planned: got %+v (plan %+v), want stage plan and plan %+v", got, got.Plan, wantPlan)
	}

	g.music.update(idA, func(s *fakeSong) {
		s.events = append(s.events, ev(7, "lm_progress", map[string]any{"stage": "music", "tokens": 40}))
		s.progress = map[string]any{"event": "generation_progress", "stage": "music", "current": 40, "total": 160}
	})
	if got := g.getTake(idA); got.Stage != workerapi.StageMusic || got.Fraction != 0.25 {
		t.Errorf("music tokens: got %+v, want stage music at 0.25", got)
	}

	// A stage that cannot say how long it will be.
	g.music.update(idA, func(s *fakeSong) {
		s.progress = map[string]any{"stage": "music", "current": 90, "total": nil}
	})
	if got := g.getTake(idA); got.Stage != workerapi.StageMusic || got.Fraction != 0 {
		t.Errorf("open-ended: got %+v, want stage music without a fraction", got)
	}

	g.music.update(idA, func(s *fakeSong) {
		s.events = append(s.events,
			ev(8, "dit", map[string]any{"start": 0, "end": 250}),
			ev(9, "decoder", map[string]any{"start": 0, "end": 250}),
			ev(10, "first_pcm", map[string]any{"samples": 480000}),
			ev(11, "audio", map[string]any{"start": 0, "end": 480000, "sample_rate": 48000}),
			ev(12, "audio", map[string]any{"start": 480000, "end": 720000, "sample_rate": 48000}))
		s.progress = map[string]any{"stage": "dit", "current": 9, "total": 8}
	})
	// Overshoot is clamped: the app draws the fraction as a bar.
	if got := g.getTake(idA); got.Stage != workerapi.StageMusic || got.Fraction != 1 || got.Seconds != 15 {
		t.Errorf("audio: got %+v, want stage music at 1 with 15 s", got)
	}

	g.music.update(idA, func(s *fakeSong) {
		s.status = "complete"
		s.progress = nil
		s.events = append(s.events, ev(13, "status", map[string]any{"status": "complete", "samples": 720000}))
	})
	got = g.getTake(idA)
	want := workerapi.Take{ID: idA, Status: workerapi.StatusDone, Seed: 9, Seconds: 15, Plan: got.Plan}
	if !reflect.DeepEqual(got, want) || *got.Plan != wantPlan {
		t.Errorf("done: got %+v, want %+v", got, want)
	}

	// A take that is over is answered from memory: the events were read to the end.
	before := g.music.count("GET /api/sessions/" + idA + "/events")
	if again := g.getTake(idA); !reflect.DeepEqual(again, want) {
		t.Errorf("done, asked again: got %+v, want %+v", again, want)
	}
	if after := g.music.count("GET /api/sessions/" + idA + "/events"); after != before {
		t.Errorf("a finished take cost %d more calls", after-before)
	}
}

func TestTakeFailedSaysWhy(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "failed", seed: 1, events: []map[string]any{
		ev(1, "error", map[string]any{"message": "first"}),
		ev(2, "warning", map[string]any{"message": "not this"}),
		ev(3, "error", map[string]any{"message": "out of memory"}),
	}})
	if got := g.getTake(idA); got.Status != workerapi.StatusFailed || got.Error != "out of memory" {
		t.Errorf("got %+v, want failed with the last error", got)
	}
	g.music.add(idB, &fakeSong{status: "failed", seed: 1})
	if got := g.getTake(idB); got.Error == "" {
		t.Errorf("no error event: got %+v, want some reason", got)
	}
}

func TestTakeReadsEventsPageByPage(t *testing.T) {
	g := newRig(t, nil)
	s := &fakeSong{status: "running", seed: 1}
	for seq := 1; seq <= 600; seq++ {
		switch seq {
		case 2:
			s.events = append(s.events, ev(seq, "metadata", map[string]any{"metadata": map[string]any{"bpm": 90}}))
		case 599:
			s.events = append(s.events, ev(seq, "audio", map[string]any{"start": 0, "end": 96000}))
		default:
			s.events = append(s.events, ev(seq, "lm_progress", map[string]any{"stage": "music", "tokens": seq}))
		}
	}
	g.music.add(idA, s)
	got := g.getTake(idA)
	if got.Plan == nil || got.Plan.BPM != 90 || got.Seconds != 2 || got.Stage != workerapi.StageMusic {
		t.Errorf("got %+v (plan %+v), want the plan of page 1 and the audio of page 3", got, got.Plan)
	}
	if want := []string{"0", "256", "512"}; !reflect.DeepEqual(g.music.sinces, want) {
		t.Errorf("since of the calls: got %v, want %v", g.music.sinces, want)
	}

	// The next poll reads only what is new.
	g.music.update(idA, func(s *fakeSong) {
		s.events = append(s.events, ev(601, "audio", map[string]any{"start": 96000, "end": 144000}))
	})
	if got := g.getTake(idA); got.Seconds != 3 {
		t.Errorf("after one more event: got %+v, want 3 s", got)
	}
	if want := []string{"0", "256", "512", "600"}; !reflect.DeepEqual(g.music.sinces, want) {
		t.Errorf("since of the calls: got %v, want %v", g.music.sinces, want)
	}
}

func TestTakeUnknown(t *testing.T) {
	g := newRig(t, nil)
	for _, path := range []string{
		workerapi.TakePath(idA), workerapi.AudioPath(idA), workerapi.TakePath("nope"), workerapi.AudioPath("ABC"),
	} {
		status, raw, _ := g.do(http.MethodGet, path, nil)
		if status != 404 || errorOf(t, raw) == "" {
			t.Errorf("GET %s: got %d %s, want 404", path, status, raw)
		}
	}
	for _, path := range []string{workerapi.StopPath(idA), workerapi.StopPath("nope")} {
		status, raw, _ := g.do(http.MethodPost, path, nil)
		if status != 404 {
			t.Errorf("POST %s: got %d %s, want 404", path, status, raw)
		}
	}
	// An id that is no service id never reaches the service.
	if n := g.music.count("GET /api/sessions/nope"); n != 0 {
		t.Errorf("the service was asked about a malformed id %d times", n)
	}
	// An unknown take leaves nothing behind in the cache.
	g.srv.mu.Lock()
	n := len(g.srv.takes)
	g.srv.mu.Unlock()
	if n != 0 {
		t.Errorf("%d unknown takes cached", n)
	}
}

func TestTakeServiceNotReady(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "running", seed: 1})
	g.music.mu.Lock()
	g.music.down = 503
	g.music.mu.Unlock()
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, workerapi.TakePath(idA)},
		{http.MethodPost, workerapi.StopPath(idA)},
		{http.MethodGet, workerapi.AudioPath(idA)},
	} {
		if status, raw, _ := g.do(c.method, c.path, nil); status != 503 {
			t.Errorf("%s %s: got %d %s, want 503", c.method, c.path, status, raw)
		}
	}
}

func TestStop(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "running", seed: 3, events: []map[string]any{
		ev(1, "audio", map[string]any{"start": 0, "end": 240000}),
	}})
	status, raw, _ := g.do(http.MethodPost, workerapi.StopPath(idA), nil)
	got := mustJSON[workerapi.Take](t, raw)
	want := workerapi.Take{ID: idA, Status: workerapi.StatusStopped, Seed: 3, Seconds: 5}
	if status != 200 || !reflect.DeepEqual(got, want) {
		t.Errorf("stop: got %d %+v, want %+v", status, got, want)
	}
	if !reflect.DeepEqual(g.music.stops, []string{idA}) {
		t.Errorf("stops at the service: %v", g.music.stops)
	}

	// A take that is over is not stopped again: the service refuses that.
	status, raw, _ = g.do(http.MethodPost, workerapi.StopPath(idA), nil)
	if got := mustJSON[workerapi.Take](t, raw); status != 200 || !reflect.DeepEqual(got, want) {
		t.Errorf("stop again: got %d %+v, want %+v", status, got, want)
	}
	if len(g.music.stops) != 1 {
		t.Errorf("stops at the service: %v, want one", g.music.stops)
	}
}

func TestTakeCacheForgetsFinishedTakes(t *testing.T) {
	g := newRig(t, nil)
	for i := range maxTakes - 1 {
		g.srv.takes[sprint(i)] = &take{final: true}
	}
	running := g.srv.take(idA) // fills the cache
	inUse := &take{final: true}
	inUse.mu.Lock() // someone reads it right now
	g.srv.mu.Lock()
	g.srv.takes["in use"] = inUse
	g.srv.mu.Unlock()

	fresh := g.srv.take(idB)
	inUse.mu.Unlock()
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.takes) != 3 || g.srv.takes[idA] != running || g.srv.takes[idB] != fresh || g.srv.takes["in use"] != inUse {
		t.Errorf("%d takes cached, want the running one, the one in use and the new one", len(g.srv.takes))
	}
}

func TestLockHeldUntilTheLastTakeEnds(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA, idB}
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x", Count: 2}); status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	if lockFree(g.lock) {
		t.Fatal("the render lock is free while takes run")
	}
	status, raw, _ := g.do(http.MethodGet, workerapi.PathInfo, nil)
	if info := mustJSON[workerapi.Info](t, raw); status != 200 || !info.Busy {
		t.Errorf("info while we hold the lock: %+v, want busy", info)
	}

	// polled waits until the watcher has asked about id twice more: a round that began before a change, and one
	// that saw it.
	polled := func(id string) {
		t.Helper()
		key := "GET /api/sessions/" + id
		from := g.music.count(key)
		waittest.For(t, "the watcher to ask about "+id, func() bool { return g.music.count(key) >= from+2 })
	}
	polled(idB)
	if lockFree(g.lock) {
		t.Fatal("the render lock was released while both takes run")
	}

	g.music.update(idA, func(s *fakeSong) { s.status = "complete" })
	polled(idB)
	if lockFree(g.lock) {
		t.Fatal("the render lock was released while the second take still runs")
	}

	g.music.update(idB, func(s *fakeSong) { s.status = "paused" })
	polled(idB)
	if lockFree(g.lock) {
		t.Fatal("the render lock was released for a paused take, which may resume")
	}

	g.music.update(idB, func(s *fakeSong) { s.status = "failed" })
	waittest.For(t, "the render lock to be released", func() bool { return lockFree(g.lock) })

	// And taken again for the next request.
	g.music.mu.Lock()
	g.music.nextIDs = []string{idC}
	g.music.mu.Unlock()
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 200 {
		t.Fatalf("second record: %d %s", status, raw)
	}
	if lockFree(g.lock) {
		t.Error("the render lock is free while the next take runs")
	}
}

func TestLockHeldElsewhereRefusesTheRequest(t *testing.T) {
	g := newRig(t, nil)
	release := holdLock(t, g.lock)
	g.music.nextIDs = []string{idA}
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"})
	if status != 503 || errorOf(t, raw) == "" {
		t.Errorf("got %d %s, want 503", status, raw)
	}
	if n := len(g.music.created); n != 0 {
		t.Errorf("the service got %d requests while the lock was held elsewhere", n)
	}
	release()
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 200 {
		t.Errorf("after the release: %d %s, want 200", status, raw)
	}
}

func TestLockJoinedByASecondRequest(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA}
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	g.music.mu.Lock()
	g.music.nextIDs = []string{idB}
	g.music.mu.Unlock()
	// The lock is ours already: the service queues the take, the worker must not refuse itself.
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "y"}); status != 200 {
		t.Fatalf("second record: %d %s", status, raw)
	}
	g.music.update(idA, func(s *fakeSong) { s.status = "complete" })
	key := "GET /api/sessions/" + idB
	from := g.music.count(key)
	waittest.For(t, "the watcher to ask about the second take", func() bool { return g.music.count(key) >= from+2 })
	if lockFree(g.lock) {
		t.Fatal("the render lock was released while the second request's take runs")
	}
	g.music.update(idB, func(s *fakeSong) { s.status = "stopped" })
	waittest.For(t, "the render lock to be released", func() bool { return lockFree(g.lock) })
}

func TestLockReleasedWhenTheServiceIsGone(t *testing.T) {
	for name, vanish := range map[string]func(*rig){
		"not ready":   func(g *rig) { g.music.mu.Lock(); g.music.down = 503; g.music.mu.Unlock() },
		"unreachable": func(g *rig) { g.music.srv.Close() },
		"deleted":     func(g *rig) { g.music.mu.Lock(); delete(g.music.songs, idA); g.music.mu.Unlock() },
	} {
		g := newRig(t, nil)
		g.music.nextIDs = []string{idA}
		if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 200 {
			t.Fatalf("%s: record: %d %s", name, status, raw)
		}
		if lockFree(g.lock) {
			t.Fatalf("%s: the render lock is free while the take runs", name)
		}
		vanish(g)
		waittest.For(t, name+": the render lock to be released", func() bool { return lockFree(g.lock) })
	}
}

func TestLockKeptThroughABrokenReply(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA}
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	// A failing model process says nothing about the take: the lock stays.
	g.music.mu.Lock()
	g.music.down = 502
	g.music.mu.Unlock()
	key := "GET /api/sessions/" + idA
	from := g.music.count(key)
	waittest.For(t, "the watcher to ask twice", func() bool { return g.music.count(key) >= from+2 })
	if lockFree(g.lock) {
		t.Fatal("the render lock was released on a 502")
	}
}

func TestCloseReleasesTheLock(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA}
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 200 {
		t.Fatalf("record: %d %s", status, raw)
	}
	if lockFree(g.lock) {
		t.Fatal("the render lock is free while the take runs")
	}
	g.srv.Close()
	if !lockFree(g.lock) {
		t.Error("the render lock outlived the worker")
	}
	// Shut down: nothing new is started.
	g.music.mu.Lock()
	g.music.nextIDs = []string{idB}
	g.music.mu.Unlock()
	if status, _, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 500 {
		t.Errorf("record after Close: %d, want 500", status)
	}
	g.music.add(idC, &fakeSong{status: "complete", seed: 1, flac: []byte("x")})
	if status, _, _ := g.do(http.MethodGet, workerapi.AudioPath(idC), nil); status != 500 {
		t.Errorf("audio after Close: %d, want 500", status)
	}
}

func TestLockPathUnusable(t *testing.T) {
	g := newRig(t, func(c *Config, _ *rig) {
		// The lock's directory cannot be made: a file is in the way.
		block := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(block, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		c.LockPath = filepath.Join(block, "sub", ".render.lock")
	})
	g.music.nextIDs = []string{idA}
	if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 500 {
		t.Errorf("got %d %s, want 500", status, raw)
	}
	if n := len(g.music.created); n != 0 {
		t.Errorf("the service got %d requests without the lock", n)
	}
}

func TestFlockFileReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".render.lock")
	// A lock file another user's tool made: readable, not writable.
	if err := os.WriteFile(path, nil, 0o400); err != nil {
		t.Fatal(err)
	}
	f, err := flockFile(path)
	if err != nil {
		t.Fatalf("read-only lock file: %v", err)
	}
	if _, err := flockFile(path); !errors.Is(err, errLocked) {
		t.Errorf("second flock: got %v, want errLocked", err)
	}
	_ = f.Close()
}
