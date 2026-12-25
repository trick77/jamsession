package worker

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

func TestRetake(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete", seed: 7})
	g.music.nextIDs = []string{idB, idC}
	status, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idA),
		workerapi.RetakeRequest{Seconds: 30.5, Seed: 43, Count: 2})
	if status != 200 {
		t.Fatalf("retake: %d %s", status, raw)
	}
	got := mustJSON[workerapi.RecordResponse](t, raw)
	want := []workerapi.Take{
		{ID: idB, Status: workerapi.StatusQueued, Seed: 43},
		{ID: idC, Status: workerapi.StatusQueued, Seed: 44},
	}
	if len(got.Takes) != 2 || got.Takes[0] != want[0] || got.Takes[1] != want[1] {
		t.Errorf("answer: %+v, want %+v", got.Takes, want)
	}
	// One call per take, each with the cut and its own seed.
	calls := g.music.retaken()
	if len(calls) != 2 {
		t.Fatalf("the service got %d retakes, want 2", len(calls))
	}
	for i, c := range calls {
		if c["of"] != idA || c["seconds"] != 30.5 || c["seed"] != float64(43+i) || len(c) != 3 {
			t.Errorf("retake %d: %v, want seconds 30.5 and seed %d of %s", i, c, 43+i, idA)
		}
	}
	if got := g.getTake(idC); got.Seed != 44 {
		t.Errorf("take %s: seed %d, want 44", idC, got.Seed)
	}

	// A retake renders: the lock is held until the last new take is over.
	if lockFree(g.lock) {
		t.Fatal("render lock free while the retakes render")
	}
	g.music.update(idB, func(s *fakeSong) { s.status = "complete" })
	polledTwice(t, g, idC)
	if lockFree(g.lock) {
		t.Error("render lock free with a retake still under way")
	}
	g.music.update(idC, func(s *fakeSong) { s.status = "stopped" })
	waittest.For(t, "the render lock to be released", func() bool { return lockFree(g.lock) })
}

func TestRetakeDrawsASeed(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "stopped"})
	g.music.nextIDs = []string{idB, idC}
	status, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 12, Count: 2})
	if status != 200 {
		t.Fatalf("retake: %d %s", status, raw)
	}
	got := mustJSON[workerapi.RecordResponse](t, raw)
	calls := g.music.retaken()
	if len(got.Takes) != 2 || len(calls) != 2 {
		t.Fatalf("got %d takes from %d calls, want 2 from 2", len(got.Takes), len(calls))
	}
	// The service refuses a retake without a seed: the worker sends one, and says which.
	first := got.Takes[0].Seed
	if first <= 0 || got.Takes[1].Seed != first+1 {
		t.Errorf("seeds %d and %d, want a drawn one and the next", first, got.Takes[1].Seed)
	}
	if calls[0]["seed"] != float64(first) || calls[1]["seed"] != float64(first+1) {
		t.Errorf("the service got the seeds %v and %v, want %d and %d", calls[0]["seed"], calls[1]["seed"], first, first+1)
	}
}

func TestRetakeRepeatedWithItsKeyStartsNothing(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete"})
	g.music.nextIDs = []string{idB, idC}
	req := workerapi.RetakeRequest{Seconds: 20, Seed: 5, Key: "k1"}
	status, first, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), req)
	if status != 200 {
		t.Fatalf("retake: %d %s", status, first)
	}
	status, again, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), req)
	if status != 200 || !bytes.Equal(first, again) {
		t.Errorf("repeat: got %d %s, want the first answer %s", status, again, first)
	}
	if n := len(g.music.retaken()); n != 1 {
		t.Errorf("the service got %d retakes, want 1", n)
	}
	// A record request with the same key is another request.
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x", Key: "k1"})
	if got := mustJSON[workerapi.RecordResponse](t, raw); status != 200 || len(got.Takes) != 1 || got.Takes[0].ID != idC {
		t.Errorf("record with the retake's key: got %d %s, want the take %s", status, raw, idC)
	}
}

func TestRetakeOfATakeThatStillRuns(t *testing.T) {
	g := newRig(t, nil)
	for _, status := range []string{"queued", "running", "pausing"} {
		g.music.add(idA, &fakeSong{status: status})
		code, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 10})
		if code != http.StatusConflict || !strings.Contains(errorOf(t, raw), "still running") {
			t.Errorf("%s take: got %d %s, want 409 and why", status, code, raw)
		}
	}
	// The service would have taken these retakes, and ended the running take for them.
	if n := len(g.music.retaken()); n != 0 {
		t.Errorf("the service got %d retakes, want none", n)
	}
	if !lockFree(g.lock) {
		t.Error("render lock held after refused retakes")
	}
	// A paused take is at rest.
	g.music.add(idA, &fakeSong{status: "paused"})
	g.music.nextIDs = []string{idB}
	if code, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 10}); code != 200 {
		t.Errorf("paused take: got %d %s, want 200", code, raw)
	}
}

func TestRetakeServiceNotReady(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete"})
	// The models load: already the look at the take says so.
	g.music.mu.Lock()
	g.music.down = 503
	g.music.mu.Unlock()
	code, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 10, Key: "k"})
	if code != http.StatusServiceUnavailable {
		t.Errorf("service loading: got %d %s, want 503", code, raw)
	}
	// The retake itself is refused that way: nothing is held or remembered, the next try reaches the service.
	g.music.mu.Lock()
	g.music.down = 0
	g.music.retakeReply = func(n int) (int, any) {
		if n == 1 {
			return 503, map[string]any{"error": "models are loading"}
		}
		return 0, nil
	}
	g.music.nextIDs = []string{idB}
	g.music.mu.Unlock()
	code, raw, _ = g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 10, Key: "k"})
	if code != http.StatusServiceUnavailable || !strings.Contains(errorOf(t, raw), "models are loading") {
		t.Errorf("retake refused: got %d %s, want 503 and the service's reason", code, raw)
	}
	if !lockFree(g.lock) {
		t.Error("render lock held after a refused retake")
	}
	code, raw, _ = g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 10, Key: "k"})
	if got := mustJSON[workerapi.RecordResponse](t, raw); code != 200 || len(got.Takes) != 1 || got.Takes[0].ID != idB {
		t.Errorf("next try: got %d %s, want the take %s", code, raw, idB)
	}

	// Another tool renders, once the worker's own take is over.
	g.music.update(idB, func(s *fakeSong) { s.status = "complete" })
	waittest.For(t, "the render lock to be released", func() bool { return lockFree(g.lock) })
	release := holdLock(t, g.lock)
	defer release()
	g.music.add(idC, &fakeSong{status: "complete"})
	before := len(g.music.retaken())
	code, raw, _ = g.do(http.MethodPost, workerapi.RetakePath(idC), workerapi.RetakeRequest{Seconds: 10})
	if code != http.StatusServiceUnavailable || len(g.music.retaken()) != before {
		t.Errorf("lock held elsewhere: got %d %s, want 503 and no call to the service", code, raw)
	}
}

func TestRetakeRefused(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete"})
	refuse := func(from int) {
		g.music.mu.Lock()
		defer g.music.mu.Unlock()
		g.music.retakes = nil
		g.music.retakeReply = func(n int) (int, any) {
			if n >= from {
				return 400, map[string]any{"error": "Pause the running version first"}
			}
			return 0, nil
		}
	}

	// The first: the service's reason reaches the app.
	refuse(1)
	code, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 10, Count: 2})
	if code != http.StatusBadRequest || errorOf(t, raw) != "Pause the running version first" {
		t.Errorf("first refused: got %d %s, want 400 and the reason", code, raw)
	}
	if n := len(g.music.retaken()); n != 1 {
		t.Errorf("the service got %d retakes after refusing the first, want 1", n)
	}
	if !lockFree(g.lock) {
		t.Error("render lock held after a refused retake")
	}

	// A later one: the take that started renders, the app must learn its id.
	refuse(2)
	g.music.mu.Lock()
	g.music.nextIDs = []string{idB}
	g.music.mu.Unlock()
	code, raw, _ = g.do(http.MethodPost, workerapi.RetakePath(idA), workerapi.RetakeRequest{Seconds: 10, Count: 3})
	if got := mustJSON[workerapi.RecordResponse](t, raw); code != 200 || len(got.Takes) != 1 || got.Takes[0].ID != idB {
		t.Errorf("second refused: got %d %s, want the take %s alone", code, raw, idB)
	}
	if n := len(g.music.retaken()); n != 2 {
		t.Errorf("the service got %d retakes, want 2: none after a refusal", n)
	}
	if lockFree(g.lock) || g.pendingCount() != 1 {
		t.Error("render lock not held for the take that started")
	}
}

func TestRetakeRefusesBadRequests(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "complete"})
	for name, req := range map[string]workerapi.RetakeRequest{
		"count":   {Seconds: 10, Count: 9},
		"seconds": {Seconds: -1},
		"seed":    {Seconds: 10, Seed: -3},
	} {
		if code, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idA), req); code != http.StatusBadRequest {
			t.Errorf("%s: got %d %s, want 400", name, code, raw)
		}
	}
	// The service answers a POST for a song it does not know with 400.
	if code, raw, _ := g.do(http.MethodPost, workerapi.RetakePath(idB), workerapi.RetakeRequest{Seconds: 10}); code != http.StatusNotFound {
		t.Errorf("unknown take: got %d %s, want 404", code, raw)
	}
	if n := len(g.music.retaken()); n != 0 {
		t.Errorf("the service got %d retakes, want none", n)
	}
}
