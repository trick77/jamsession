package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestSongs(t *testing.T) {
	s := open(t)
	if err := s.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Songs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty store: got %#v, want an empty, non-nil list", got)
	}

	at := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }
	first, err := s.AddSong(t.Context(), "Nachtzug nach Chur")
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return at.Add(time.Minute) }
	second, err := s.AddSong(t.Context(), "Bergluft")
	if err != nil {
		t.Fatal(err)
	}
	if got, err = s.Songs(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != second || got[1] != first {
		t.Fatalf("got %#v, want newest first: %#v, %#v", got, second, first)
	}
}

// A second Open finds the schema in place and the rows still there.
func TestOpen_Reopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSong(t.Context(), "Kaffee um vier"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	got, err := s.Songs(t.Context())
	if err != nil || len(got) != 1 || got[0].Title != "Kaffee um vier" {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestOpen_Unwritable(t *testing.T) {
	// A data directory below a regular file cannot be created.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), filepath.Join(file, "sub"))
	if err == nil {
		_ = s.Close()
		t.Fatal("Open below a regular file: no error")
	}
}

func TestClosed(t *testing.T) {
	s := open(t)
	_ = s.Close()
	if _, err := s.Songs(t.Context()); err == nil {
		t.Error("Songs on a closed store: no error")
	}
	if _, err := s.AddSong(t.Context(), "x"); err == nil {
		t.Error("AddSong on a closed store: no error")
	}
}
