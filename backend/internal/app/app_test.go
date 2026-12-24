package app

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/trick77/jamsession/backend/internal/store"
)

func newApp(t *testing.T) (*store.Store, http.Handler) {
	t.Helper()
	st, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	static := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "shell") })
	a := &App{Store: st, Log: slog.New(slog.DiscardHandler)}
	return st, a.Handler(static)
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestSongs(t *testing.T) {
	st, h := newApp(t)

	w := get(h, "/api/songs")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty: %d %q, want 200 []", w.Code, w.Body.String())
	}

	want, err := st.AddSong(t.Context(), "Nachtzug nach Chur")
	if err != nil {
		t.Fatal(err)
	}
	w = get(h, "/api/songs")
	var got []store.Song
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("%v in %q", err, w.Body.String())
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	if !strings.Contains(w.Body.String(), `"createdAt"`) {
		t.Errorf("field names: %s", w.Body.String())
	}
}

func TestSongs_StoreDown(t *testing.T) {
	st, h := newApp(t)
	_ = st.Close()
	w := get(h, "/api/songs")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", w.Code)
	}
	// The cause goes to the log, not to the caller.
	if strings.Contains(w.Body.String(), "sql") || strings.Contains(w.Body.String(), "closed") {
		t.Errorf("body leaks the cause: %s", w.Body.String())
	}
}

func TestRoutes(t *testing.T) {
	_, h := newApp(t)
	for path, want := range map[string]int{
		"/":            http.StatusOK,
		"/songs/abc":   http.StatusOK,
		"/api/nothing": http.StatusNotFound,
		"/api/":        http.StatusNotFound,
		"/readyz":      http.StatusNotFound, // kit's probes answer this host only; httptest's peer is 192.0.2.1
	} {
		if w := get(h, path); w.Code != want {
			t.Errorf("%s: status %d, want %d", path, w.Code, want)
		}
	}
	if body := get(h, "/songs/abc").Body.String(); body != "shell" {
		t.Errorf("app route: %q, want the shell", body)
	}
	if ct := get(h, "/api/nothing").Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("unknown API path: Content-Type %q, want JSON", ct)
	}
	for _, path := range []string{"/readyz", "/healthz"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = "127.0.0.1:50000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("%s from this host: status %d, want 200", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/songs", nil))
	// Nothing writes yet: the catch-all answers.
	if w.Code != http.StatusNotFound {
		t.Errorf("POST /api/songs: status %d, want 404", w.Code)
	}
}
