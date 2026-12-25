package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

var _ Worker = (*Client)(nil)

// newWorker is a worker with one take, "w1", and the request it was last asked to record.
func newWorker(t *testing.T) (*Client, *workerapi.RecordRequest) {
	t.Helper()
	var got workerapi.RecordRequest
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, workerapi.Info{Name: "mac", Ready: true, Model: "flash"})
	})
	mux.HandleFunc("POST /v1/takes", func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q, want application/json", ct)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("request body: %v", err)
		}
		reply(w, workerapi.RecordResponse{Takes: []workerapi.Take{{ID: "w1", Status: workerapi.StatusQueued, Seed: 7}}})
	})
	mux.HandleFunc("GET /v1/takes/w1", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, workerapi.Take{ID: "w1", Status: workerapi.StatusRunning, Stage: workerapi.StageMusic, Fraction: 0.5,
			Plan: &workerapi.Plan{BPM: 120}})
	})
	mux.HandleFunc("POST /v1/takes/w1/stop", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, workerapi.Take{ID: "w1", Status: workerapi.StatusStopped})
	})
	mux.HandleFunc("GET /v1/takes/w1/audio.mp3", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("mp3 bytes"))
	})
	mux.HandleFunc("POST /v1/takes/w1/retake", func(w http.ResponseWriter, r *http.Request) {
		var req workerapi.RetakeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("request body: %v", err)
		}
		// The seed comes back, so the test sees what arrived.
		reply(w, workerapi.RecordResponse{Takes: []workerapi.Take{{ID: "w2", Status: workerapi.StatusQueued,
			Seed: req.Seed, Seconds: req.Seconds, Stage: req.Key, Fraction: float64(req.Count)}}})
	})
	mux.HandleFunc("POST /v1/takes/w1/lines", func(w http.ResponseWriter, r *http.Request) {
		var req workerapi.AlignRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("request body: %v", err)
		}
		reply(w, workerapi.Alignment{Fidelity: 0.5, Extra: 0.25, Lines: []workerapi.Line{
			{Index: 1, Text: req.Lyrics, Section: req.Language, State: workerapi.LineSure, Start: 1, End: 2}}})
	})
	mux.HandleFunc("POST /v1/takes/gone/lines", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotImplemented)
		reply(w, workerapi.Error{Error: "no aligner installed"})
	})
	mux.HandleFunc("POST /v1/takes/odd/lines", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html>not json</html>")
	})
	mux.HandleFunc("POST /v1/takes/empty/lines", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("POST /v1/takes/cut/lines", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"fidelity": 0.5, "lines": [{"index": 1,`)
	})
	mux.HandleFunc("GET /v1/takes/gone", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		reply(w, workerapi.Error{Error: "no such take"})
	})
	mux.HandleFunc("GET /v1/takes/gone/audio.mp3", func(w http.ResponseWriter, _ *http.Request) {
		// Not an Error body: the status alone must do.
		http.Error(w, "<html>bad gateway</html>", http.StatusBadGateway)
	})
	mux.HandleFunc("GET /v1/takes/odd", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "not json")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// A trailing slash in the configured URL must not double up.
	c, err := NewClient(srv.URL+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

func TestClient(t *testing.T) {
	c, got := newWorker(t)
	ctx := waittest.Context(t)

	info, err := c.Info(ctx)
	if err != nil || !info.Ready || info.Model != "flash" || info.Name != "mac" {
		t.Fatalf("Info: %+v, %v", info, err)
	}

	req := workerapi.RecordRequest{Caption: "warm folk", Lyrics: "[verse]\nla", BPM: 96, Count: 2, Language: "de"}
	takes, err := c.Record(ctx, req)
	if err != nil || len(takes) != 1 || takes[0].ID != "w1" || takes[0].Seed != 7 {
		t.Fatalf("Record: %+v, %v", takes, err)
	}
	if *got != req {
		t.Fatalf("the worker got %+v, want %+v", *got, req)
	}

	take, err := c.Take(ctx, "w1")
	if err != nil || take.Status != workerapi.StatusRunning || take.Fraction != 0.5 || take.Plan == nil || take.Plan.BPM != 120 {
		t.Fatalf("Take: %+v, %v", take, err)
	}

	take, err = c.Stop(ctx, "w1")
	if err != nil || take.Status != workerapi.StatusStopped {
		t.Fatalf("Stop: %+v, %v", take, err)
	}

	var buf bytes.Buffer
	if err := c.Audio(ctx, "w1", &buf); err != nil || buf.String() != "mp3 bytes" {
		t.Fatalf("Audio: %q, %v", buf.String(), err)
	}
}

func TestClient_RetakeAndLines(t *testing.T) {
	c, _ := newWorker(t)
	ctx := waittest.Context(t)

	takes, err := c.Retake(ctx, "w1", workerapi.RetakeRequest{Seconds: 42.5, Seed: 7, Count: 1, Key: "r1/t1"})
	want := workerapi.Take{ID: "w2", Status: workerapi.StatusQueued, Seed: 7, Seconds: 42.5, Stage: "r1/t1", Fraction: 1}
	if err != nil || len(takes) != 1 || takes[0] != want {
		t.Fatalf("Retake: %+v, %v; want %+v", takes, err, want)
	}

	al, err := c.Lines(ctx, "w1", workerapi.AlignRequest{Lyrics: "[verse]\nla", Language: "de"})
	line := workerapi.Line{Index: 1, Text: "[verse]\nla", Section: "de", State: workerapi.LineSure, Start: 1, End: 2}
	if err != nil || al.Fidelity != 0.5 || al.Extra != 0.25 || len(al.Lines) != 1 || al.Lines[0] != line {
		t.Fatalf("Lines: %+v, %v", al, err)
	}

	// Which failures of a listening pass, and which never do.
	for id, want := range map[string]bool{"gone": true, "odd": true, "empty": true, "cut": false} {
		_, err := c.Lines(ctx, id, workerapi.AlignRequest{Lyrics: "la"})
		if err == nil {
			t.Fatalf("Lines of %q succeeded", id)
		}
		if got := unheard(err); got != want {
			t.Errorf("unheard(%v) = %v, want %v", err, got, want)
		}
	}
	for err, want := range map[error]bool{
		&StatusError{Code: 503}:                  false,
		&StatusError{Code: 429}:                  false,
		&StatusError{Code: 500}:                  true,
		&StatusError{Code: 502}:                  true,
		errors.New("dial tcp: no route to host"): false,
	} {
		if got := unheard(err); got != want {
			t.Errorf("unheard(%v) = %v, want %v", err, got, want)
		}
	}
}

func TestClient_Errors(t *testing.T) {
	c, _ := newWorker(t)
	ctx := waittest.Context(t)

	_, err := c.Take(ctx, "gone")
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusNotFound || se.Message != "no such take" {
		t.Fatalf("unknown take: %v, want a 404 with the worker's reason", err)
	}
	if got := se.Error(); got != "worker: status 404: no such take" {
		t.Errorf("error text %q", got)
	}

	err = c.Audio(ctx, "gone", io.Discard)
	if !errors.As(err, &se) || se.Code != http.StatusBadGateway || se.Message != "" {
		t.Fatalf("audio behind a failing proxy: %v, want a bare 502", err)
	}
	if got := se.Error(); got != "worker: status 502" {
		t.Errorf("error text %q", got)
	}

	if _, err := c.Take(ctx, "odd"); err == nil || errors.As(err, &se) {
		t.Fatalf("an answer that is no JSON: %v, want a decode error", err)
	}
}

func TestClient_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c, err := NewClient(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	_, err = c.Info(waittest.Context(t))
	if err == nil {
		t.Fatal("Info of a closed worker succeeded")
	}
	if refused(err) {
		t.Fatalf("no answer counted as a refusal: %v", err)
	}
}

func TestNewClient_BadURL(t *testing.T) {
	for _, u := range []string{"", "mac.lan:8090", "ftp://mac.lan", "http://", "http://a b"} {
		if _, err := NewClient(u, nil); err == nil {
			t.Errorf("NewClient(%q) accepted", u)
		}
	}
}

func TestRefused(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&StatusError{Code: 400}, true},
		{&StatusError{Code: 404}, true},
		{&StatusError{Code: 422}, true},
		{&StatusError{Code: 408}, false},
		{&StatusError{Code: 429}, false},
		{&StatusError{Code: 500}, false},
		{&StatusError{Code: 503}, false},
		{errors.New("dial tcp: no route to host"), false},
		{nil, false},
	} {
		if got := refused(tc.err); got != tc.want {
			t.Errorf("refused(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
