package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// posted is the outcome of a record request sent from a goroutine of its own.
type posted struct {
	status int
	raw    []byte
	err    error
}

// post sends a record request to base and reports instead of failing the test: it runs beside the test.
func post(ctx context.Context, base string, req workerapi.RecordRequest) posted {
	raw, err := json.Marshal(req)
	if err != nil {
		return posted{err: err}
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, base+workerapi.PathTakes, bytes.NewReader(raw))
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

// tell is a log handler that reports every record with the message msg on seen.
type tell struct {
	msg  string
	seen chan struct{}
}

func (h tell) Enabled(context.Context, slog.Level) bool { return true }
func (h tell) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h tell) WithGroup(string) slog.Handler            { return h }
func (h tell) Handle(_ context.Context, r slog.Record) error {
	if r.Message == h.msg {
		h.seen <- struct{}{}
	}
	return nil
}

// polledTwice waits until the watcher has asked about id twice more: a round that began before a change, and one
// that saw it.
func polledTwice(t *testing.T, g *rig, id string) {
	t.Helper()
	key := "GET /api/sessions/" + id
	from := g.music.count(key)
	waittest.For(t, "the watcher to ask about "+id, func() bool { return g.music.count(key) >= from+2 })
}

func (g *rig) pendingCount() int {
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	return len(g.srv.pending)
}

func TestRecordRepeatedWithItsKeyStartsNothing(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA, idB}
	req := workerapi.RecordRequest{Caption: "x", Count: 2, Seed: 5, Key: "k1"}
	status, first, _ := g.do(http.MethodPost, workerapi.PathTakes, req)
	if status != 200 {
		t.Fatalf("record: %d %s", status, first)
	}
	// The service would start other takes now: a repeat that reached it would answer with them.
	g.music.mu.Lock()
	g.music.nextIDs = []string{idC}
	g.music.mu.Unlock()
	status, again, _ := g.do(http.MethodPost, workerapi.PathTakes, req)
	if status != 200 || !bytes.Equal(first, again) {
		t.Errorf("repeat: got %d %s, want the first answer %s", status, again, first)
	}
	if n := g.music.createdCount(); n != 1 {
		t.Errorf("the service got %d requests, want 1", n)
	}
	// Another key is another request.
	req.Key = "k2"
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, req)
	if got := mustJSON[workerapi.RecordResponse](t, raw); status != 200 || len(got.Takes) != 1 || got.Takes[0].ID != idC {
		t.Errorf("other key: got %d %s, want the take %s", status, raw, idC)
	}
	if n := g.music.createdCount(); n != 2 {
		t.Errorf("the service got %d requests, want 2", n)
	}
}

func TestRecordWithoutAKeyIsNeverRemembered(t *testing.T) {
	g := newRig(t, nil)
	g.music.createReply = func() (int, any) {
		return 200, map[string]any{"id": idA, "status": "running", "options": map[string]any{"seed": 7}}
	}
	for range 2 {
		if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, workerapi.RecordRequest{Caption: "x"}); status != 200 {
			t.Fatalf("record: %d %s", status, raw)
		}
	}
	if n := g.music.createdCount(); n != 2 {
		t.Errorf("the service got %d requests, want 2", n)
	}
}

func TestRecordAtOnceWithOneKeyStartsOnce(t *testing.T) {
	waits := tell{msg: msgWaits, seen: make(chan struct{}, 4)}
	g := newRig(t, func(c *Config, _ *rig) { c.Log = slog.New(waits) })
	g.music.nextIDs = []string{idA}
	open := g.music.gateCreate()
	ctx := waittest.Context(t)
	req := workerapi.RecordRequest{Caption: "x", Key: "k1"}
	results := make(chan posted, 2)

	go func() { results <- post(ctx, g.http.URL, req) }()
	waittest.Recv(t, "the service to get the first request", g.music.createEntered)
	go func() { results <- post(ctx, g.http.URL, req) }()
	// The second request is in the worker and has found its key taken; the first has no answer yet.
	waittest.Recv(t, "the second request to wait for the first", waits.seen)
	if n := g.music.createdCount(); n != 1 {
		t.Fatalf("the service got %d requests while the first was under way, want 1", n)
	}
	open()

	a := waittest.Recv(t, "an answer", results)
	b := waittest.Recv(t, "the other answer", results)
	if a.err != nil || b.err != nil || a.status != 200 || b.status != 200 {
		t.Fatalf("answers: %d %s %v and %d %s %v, want 200 twice", a.status, a.raw, a.err, b.status, b.raw, b.err)
	}
	if !bytes.Equal(a.raw, b.raw) {
		t.Errorf("answers differ: %s and %s", a.raw, b.raw)
	}
	if got := mustJSON[workerapi.RecordResponse](t, a.raw); len(got.Takes) != 1 || got.Takes[0].ID != idA {
		t.Errorf("answer: %s, want the take %s", a.raw, idA)
	}
	if n := g.music.createdCount(); n != 1 {
		t.Errorf("the service got %d requests, want 1", n)
	}
}

func TestRecordFailedIsNotRemembered(t *testing.T) {
	for name, refuse := range map[string]func(*rig) (repair func()){
		"refused": func(g *rig) func() {
			g.music.mu.Lock()
			g.music.down = 503
			g.music.mu.Unlock()
			return func() {
				g.music.mu.Lock()
				g.music.down = 0
				g.music.mu.Unlock()
			}
		},
		"lock held elsewhere": func(g *rig) func() { return holdLock(t, g.lock) },
	} {
		g := newRig(t, nil)
		g.music.nextIDs = []string{idA}
		req := workerapi.RecordRequest{Caption: "x", Key: "k1"}
		repair := refuse(g)
		if status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, req); status != 503 {
			t.Fatalf("%s: got %d %s, want 503", name, status, raw)
		}
		repair()
		// The same key again: the failure must not come back, the request must reach the service.
		status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, req)
		if got := mustJSON[workerapi.RecordResponse](t, raw); status != 200 || len(got.Takes) != 1 || got.Takes[0].ID != idA {
			t.Errorf("%s: retry: got %d %s, want the take %s", name, status, raw, idA)
		}
		// And from here on the key is answered.
		status, again, _ := g.do(http.MethodPost, workerapi.PathTakes, req)
		if status != 200 || !bytes.Equal(raw, again) {
			t.Errorf("%s: repeat after the retry: got %d %s, want %s", name, status, again, raw)
		}
		if n := len(g.music.created); n != 1 {
			t.Errorf("%s: the service started takes %d times, want 1", name, n)
		}
	}
}

func TestAnswersAreBounded(t *testing.T) {
	g := newRig(t, nil)
	s := g.srv
	key := func(i int) string { return "k" + strconv.Itoa(i) }
	for i := range maxAnswers + 1 {
		a, first := s.claim(key(i))
		if !first {
			t.Fatalf("key %d: taken before it was used", i)
		}
		a.out = workerapi.RecordResponse{Takes: []workerapi.Take{{ID: idA, Seed: int64(i)}}}
		s.answer(key(i), a)
	}
	if n := len(s.answers); n != maxAnswers {
		t.Errorf("%d answers kept, want %d", n, maxAnswers)
	}
	if _, first := s.claim(key(maxAnswers)); first {
		t.Error("the newest answer was forgotten")
	}
	a, first := s.claim(key(1))
	if first {
		t.Fatal("an answer within the bound was forgotten")
	}
	if a.out.Takes[0].Seed != 1 {
		t.Errorf("key 1 got the answer with seed %d", a.out.Takes[0].Seed)
	}
	// The oldest made room: its key is free again.
	if _, first := s.claim(key(0)); !first {
		t.Error("the oldest answer was kept past the bound")
	}
}

func TestRecordOutlivesTheRequest(t *testing.T) {
	g := newRig(t, nil)
	g.music.nextIDs = []string{idA, idB}
	// The worker behind a front that hands out each request's context: the test must know that the worker has
	// seen the app go away, not only that the app has stopped waiting.
	seen := make(chan context.Context, 4)
	handler := g.srv.Handler()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Context()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	open := g.music.gateCreate()

	req := workerapi.RecordRequest{Caption: "x", Count: 2, Seed: 5, Key: "k1"}
	ctx, cancel := context.WithCancel(waittest.Context(t))
	defer cancel()
	result := make(chan posted, 1)
	go func() { result <- post(ctx, front.URL, req) }()
	waittest.Recv(t, "the service to get the request", g.music.createEntered)
	reqCtx := waittest.Recv(t, "the request to reach the worker", seen)

	// The app goes away while the service has the request and has not answered yet.
	cancel()
	if got := waittest.Recv(t, "the app's request to end", result); got.err == nil {
		t.Fatalf("the cancelled request was answered: %d %s", got.status, got.raw)
	}
	waittest.Done(t, "the worker to see the app go away", reqCtx.Done())
	open()

	// The app asks again with the same key and learns the takes the service started for the first request. This
	// waits for that request's answer if it is not there yet.
	status, raw, _ := g.do(http.MethodPost, workerapi.PathTakes, req)
	if status != 200 {
		t.Fatalf("repeat: %d %s", status, raw)
	}
	want := workerapi.RecordResponse{Takes: []workerapi.Take{
		{ID: idA, Status: workerapi.StatusRunning, Seed: 5},
		{ID: idB, Status: workerapi.StatusQueued, Seed: 6},
	}}
	if got := mustJSON[workerapi.RecordResponse](t, raw); !reflect.DeepEqual(got, want) {
		t.Errorf("repeat: got %+v, want %+v", got, want)
	}
	if n := g.music.createdCount(); n != 1 {
		t.Errorf("the service got %d requests, want 1", n)
	}

	// The lock is held for exactly those takes: through watcher rounds while they render, until the last ends.
	if n := g.pendingCount(); n != 2 {
		t.Errorf("the lock is held for %d takes, want 2", n)
	}
	polledTwice(t, g, idB)
	if lockFree(g.lock) {
		t.Fatal("the render lock is free while the takes render")
	}
	g.music.update(idA, func(s *fakeSong) { s.status = "complete" })
	polledTwice(t, g, idB)
	if lockFree(g.lock) {
		t.Fatal("the render lock was released while the second take renders")
	}
	g.music.update(idB, func(s *fakeSong) { s.status = "complete" })
	waittest.For(t, "the render lock to be released", func() bool { return lockFree(g.lock) })
}

func TestLockTakenForATakeFromBeforeARestart(t *testing.T) {
	// A worker that has just started: the service renders a take this process knows nothing about.
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "running", seed: 3})
	g.music.add(idB, &fakeSong{status: "complete", seed: 4})

	// A take that is over needs no lock.
	if tk := g.getTake(idB); tk.Status != workerapi.StatusDone {
		t.Fatalf("take B: %+v, want done", tk)
	}
	if !lockFree(g.lock) {
		t.Fatal("the render lock was taken for a take that is over")
	}

	if tk := g.getTake(idA); tk.Status != workerapi.StatusRunning {
		t.Fatalf("take A: %+v, want running", tk)
	}
	if lockFree(g.lock) {
		t.Fatal("the render lock is free while a take from before the restart renders")
	}
	// Asked about again: still one hold, and no second flock that would refuse itself.
	g.getTake(idA)
	if n := g.pendingCount(); n != 1 {
		t.Errorf("the lock is held for %d takes, want 1", n)
	}
	polledTwice(t, g, idA)
	if lockFree(g.lock) {
		t.Fatal("the render lock was released while the take renders")
	}
	g.music.update(idA, func(s *fakeSong) { s.status = "complete" })
	waittest.For(t, "the render lock to be released", func() bool { return lockFree(g.lock) })
}

func TestLockOfAnotherToolIsLeftAlone(t *testing.T) {
	g := newRig(t, nil)
	g.music.add(idA, &fakeSong{status: "running", seed: 3})
	release := holdLock(t, g.lock)

	// The take is under way, so the worker wants the lock for it; it must neither wait for it nor count on it.
	if tk := g.getTake(idA); tk.Status != workerapi.StatusRunning {
		t.Fatalf("take A: %+v, want running", tk)
	}
	if n := g.pendingCount(); n != 0 {
		t.Errorf("the worker counts %d takes under a lock it does not hold", n)
	}
	release()
	if !lockFree(g.lock) {
		t.Fatal("the worker holds the lock the other tool had")
	}

	// The next look at the take finds the lock free and takes it.
	g.getTake(idA)
	if lockFree(g.lock) {
		t.Fatal("the render lock is free after the other tool let go and the take still renders")
	}
}
