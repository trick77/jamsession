package store

import (
	"errors"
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

// clock makes every stamp one second later than the one before, so order by time is the order of the calls.
func clock(s *Store) {
	at := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	s.now = func() time.Time {
		at = at.Add(time.Second)
		return at
	}
}

func must[T any](t *testing.T) func(T, error) T {
	t.Helper()
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestSongs(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	check(t, s.Ping(ctx))
	if got := must[[]Song](t)(s.Songs(ctx)); got == nil || len(got) != 0 {
		t.Fatalf("empty store: got %#v, want an empty, non-nil list", got)
	}

	first := must[Song](t)(s.CreateSong(ctx, " Nachtzug "))
	second := must[Song](t)(s.CreateSong(ctx, "nachtzug"))
	third := must[Song](t)(s.CreateSong(ctx, ""))
	if first.Artist != "Nachtzug" || second.ArtistID != first.ArtistID || third.ArtistID != "" {
		t.Fatalf("artists: %#v %#v %#v, want the first two under one artist and the third under none", first, second, third)
	}
	if artists := must[[]Artist](t)(s.Artists(ctx)); len(artists) != 1 || artists[0].Name != "Nachtzug" {
		t.Fatalf("artists: %#v", artists)
	}

	// A change moves the song to the front.
	check(t, s.SetTitle(ctx, first.ID, " Nachtzug nach Chur "))
	got := must[[]Song](t)(s.Songs(ctx))
	if len(got) != 3 || got[0].ID != first.ID || got[0].Title != "Nachtzug nach Chur" || got[1].ID != third.ID {
		t.Fatalf("got %#v, want the retitled song first, then the newest", got)
	}

	check(t, s.SetArtist(ctx, third.ID, "Bergluft"))
	check(t, s.SetArtist(ctx, second.ID, ""))
	if a, b := must[Song](t)(s.Song(ctx, third.ID)), must[Song](t)(s.Song(ctx, second.ID)); a.Artist != "Bergluft" || b.Artist != "" {
		t.Fatalf("SetArtist: %#v %#v", a, b)
	}

	check(t, s.DeleteSong(ctx, second.ID))
	for name, err := range map[string]error{
		"Song":       func() error { _, err := s.Song(ctx, second.ID); return err }(),
		"DeleteSong": s.DeleteSong(ctx, second.ID),
		"SetTitle":   s.SetTitle(ctx, second.ID, "x"),
		"SetArtist":  s.SetArtist(ctx, second.ID, "x"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s on a deleted song: %v, want ErrNotFound", name, err)
		}
	}
}

func TestVersions(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))

	l1 := must[Lyrics](t)(s.AddLyrics(ctx, song.ID, "[Verse 1]\nEins", "de"))
	l2 := must[Lyrics](t)(s.AddLyrics(ctx, song.ID, "[Verse 1]\nZwei", "de"))
	st := must[Style](t)(s.AddStyle(ctx, Style{SongID: song.ID, Summary: "eher langsam", Caption: "slow folk", Genre: "Folk", BPM: 84,
		Keyscale: "A minor", Beats: 4, Seconds: 180}))
	if got := must[Lyrics](t)(s.Lyrics(ctx, l1.ID)); got != l1 {
		t.Fatalf("Lyrics: got %#v, want %#v", got, l1)
	}
	if got := must[Style](t)(s.Style(ctx, st.ID)); got != st {
		t.Fatalf("Style: got %#v, want %#v", got, st)
	}

	// Adding a version does not make it the current one.
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.LyricsID != "" || got.StyleID != "" {
		t.Fatalf("a new version became current: %#v", got)
	}
	check(t, s.UseLyrics(ctx, song.ID, l2.ID))
	check(t, s.UseStyle(ctx, song.ID, st.ID))
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.LyricsID != l2.ID || got.StyleID != st.ID {
		t.Fatalf("Use: %#v", got)
	}

	// A version of another song cannot be taken over.
	if err := s.UseLyrics(ctx, other.ID, l1.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("UseLyrics with another song's version: %v, want ErrNotFound", err)
	}
	if err := s.UseStyle(ctx, other.ID, st.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("UseStyle with another song's version: %v, want ErrNotFound", err)
	}
	if _, err := s.AddLyrics(ctx, "nope", "x", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddLyrics for an unknown song: %v, want ErrNotFound", err)
	}
	if _, err := s.AddStyle(ctx, Style{SongID: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddStyle for an unknown song: %v, want ErrNotFound", err)
	}
}

func TestThread(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, "Nachtzug"))
	other := must[Song](t)(s.CreateSong(ctx, ""))

	said := must[Item](t)(s.AddItem(ctx, Item{SongID: song.ID, Kind: ItemUser, Text: "Ein Lied über den letzten Zug"}))
	l := must[Lyrics](t)(s.AddLyrics(ctx, song.ID, "[Verse 1]\nEins", "de"))
	card := must[Item](t)(s.AddItem(ctx, Item{SongID: song.ID, Kind: ItemLyrics, Ref: l.ID}))
	must[Item](t)(s.AddItem(ctx, Item{SongID: other.ID, Kind: ItemUser, Text: "anderes"}))
	if said.Seq != 1 || card.Seq != 2 {
		t.Fatalf("seq: %d, %d, want 1, 2", said.Seq, card.Seq)
	}
	check(t, s.SetItemText(ctx, said.ID, "Ein Lied über den letzten Zug nach Chur"))
	if err := s.SetItemText(ctx, "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetItemText for an unknown item: %v, want ErrNotFound", err)
	}
	if _, err := s.AddItem(ctx, Item{SongID: "nope", Kind: ItemUser}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddItem for an unknown song: %v, want ErrNotFound", err)
	}

	all := must[Exclusion](t)(s.AddExclusion(ctx, "", " kein Autotune "))
	own := must[Exclusion](t)(s.AddExclusion(ctx, song.ID, "keine Trap-Hi-Hats"))
	gone := must[Exclusion](t)(s.AddExclusion(ctx, other.ID, "kein Saxophon"))
	check(t, s.RemoveExclusion(ctx, gone.ID))
	if err := s.RemoveExclusion(ctx, gone.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("RemoveExclusion twice: %v, want ErrNotFound", err)
	}
	check(t, s.AddRun(ctx, Run{SongID: song.ID, Role: "write", Model: "m", Prompt: "lyrics-1", InputTokens: 10}))
	check(t, s.AddRun(ctx, Run{Role: "chat", Model: "m"}))

	rec := must[Recording](t)(s.AddRecording(ctx, song.ID, l.ID, "", []int64{7, 8}))
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Items) != 2 || th.Items[0].Text != "Ein Lied über den letzten Zug nach Chur" || th.Items[1].Ref != l.ID {
		t.Errorf("items: %#v", th.Items)
	}
	if len(th.Lyrics) != 1 || len(th.Styles) != 0 || th.Styles == nil {
		t.Errorf("versions: %#v %#v", th.Lyrics, th.Styles)
	}
	if len(th.Recordings) != 1 || th.Recordings[0].ID != rec.ID || len(th.Recordings[0].Takes) != 2 {
		t.Errorf("recordings: %#v", th.Recordings)
	}
	if len(th.Exclusions) != 2 || th.Exclusions[0] != all || th.Exclusions[0].Text != "kein Autotune" || th.Exclusions[1] != own {
		t.Errorf("exclusions: %#v, want the one for every song, then the song's own", th.Exclusions)
	}
	if _, err := s.Thread(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Thread of an unknown song: %v, want ErrNotFound", err)
	}

	// Deleting the song takes its thread, versions, recordings and takes with it.
	check(t, s.DeleteSong(ctx, song.ID))
	for _, table := range []string{"items", "lyrics", "recordings", "takes"} {
		var n int
		check(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE song_id = ?`, song.ID).Scan(&n))
		if n != 0 {
			t.Errorf("%s: %d rows left after the song was deleted", table, n)
		}
	}
	var runs int
	check(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs`).Scan(&runs))
	if runs != 2 {
		t.Errorf("runs: %d, want both kept", runs)
	}
}

func TestRecordings(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))

	if _, ok, err := s.ClaimRecording(ctx); ok || err != nil {
		t.Fatalf("ClaimRecording on an empty queue: %v, %v", ok, err)
	}
	if _, err := s.AddRecording(ctx, "nope", "", "", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddRecording for an unknown song: %v, want ErrNotFound", err)
	}
	first := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{7, 8}))
	second := must[Recording](t)(s.AddRecording(ctx, other.ID, "l", "s", []int64{0}))
	third := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{9}))
	if n := must[int](t)(s.QueuedBefore(ctx, third.ID)); n != 2 {
		t.Errorf("QueuedBefore the third: %d, want 2", n)
	}
	if n := must[int](t)(s.OpenRecordings(ctx)); n != 3 {
		t.Errorf("OpenRecordings: %d, want 3", n)
	}

	got, ok, err := s.ClaimRecording(ctx)
	if err != nil || !ok || got.ID != first.ID || got.Status != RecordingRunning || len(got.Takes) != 2 || got.Takes[0].Seed != 7 {
		t.Fatalf("ClaimRecording: %#v, %v, %v, want the oldest, running, with its takes in order", got, ok, err)
	}
	if running := must[[]Recording](t)(s.RunningRecordings(ctx)); len(running) != 1 || running[0].ID != first.ID || len(running[0].Takes) != 2 {
		t.Fatalf("RunningRecordings: %#v", running)
	}

	take := got.Takes[0]
	take.WorkerRef, take.Status, take.Stage, take.Fraction = "w1", TakeRunning, "music", 0.5
	check(t, s.UpdateTake(ctx, take))
	take.Status, take.Stage, take.Fraction, take.Plan, take.Seconds, take.Audio = TakeDone, "", 1, `{"bpm":84}`, 181.5, "a.mp3"
	check(t, s.UpdateTake(ctx, take))
	check(t, s.SetReasons(ctx, map[string]string{take.ID: "singt den ganzen Text"}))
	take.Reason = "" // a stale take written back does not wipe the reason
	check(t, s.UpdateTake(ctx, take))
	check(t, s.SetSeed(ctx, take.ID, 42))
	check(t, s.RateTake(ctx, take.ID, 1))
	check(t, s.UseTake(ctx, song.ID, take.ID))
	stored := must[Take](t)(s.Take(ctx, take.ID))
	if stored.Status != TakeDone || stored.Plan != `{"bpm":84}` || stored.Seconds != 181.5 || !stored.HasAudio ||
		stored.Seed != 42 || stored.Rating != 1 || stored.WorkerRef != "w1" || stored.Reason != "singt den ganzen Text" {
		t.Errorf("take: %#v", stored)
	}
	if files := must[[]string](t)(s.AudioFiles(ctx, song.ID)); len(files) != 1 || files[0] != "a.mp3" {
		t.Errorf("AudioFiles: %#v", files)
	}
	if err := s.UseTake(ctx, other.ID, take.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("UseTake with another song's take: %v, want ErrNotFound", err)
	}
	for name, err := range map[string]error{
		"UpdateTake": s.UpdateTake(ctx, Take{ID: "nope", Status: TakeDone}),
		"SetSeed":    s.SetSeed(ctx, "nope", 1),
		"RateTake":   s.RateTake(ctx, "nope", 1),
		"Take":       func() error { _, err := s.Take(ctx, "nope"); return err }(),
		"Recording":  func() error { _, err := s.Recording(ctx, "nope"); return err }(),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s for an unknown id: %v, want ErrNotFound", name, err)
		}
	}

	// Cancelling returns what was open, and the job that notices it cannot turn the cancel into done.
	cancelled := must[[]Recording](t)(s.CancelRecordings(ctx, song.ID))
	if len(cancelled) != 2 || cancelled[0].ID != first.ID || cancelled[0].Takes[0].WorkerRef != "w1" || cancelled[1].ID != third.ID {
		t.Fatalf("CancelRecordings: %#v, want the song's running and queued recordings with their takes", cancelled)
	}
	check(t, s.FinishRecording(ctx, first.ID, RecordingDone, ""))
	if r := must[Recording](t)(s.Recording(ctx, first.ID)); r.Status != RecordingCancelled || r.FinishedAt.IsZero() {
		t.Errorf("a cancelled recording was finished as %q", r.Status)
	}

	// The other song's recording is untouched and next.
	got, ok, err = s.ClaimRecording(ctx)
	if err != nil || !ok || got.ID != second.ID {
		t.Fatalf("ClaimRecording after the cancel: %#v, %v, %v, want the other song's", got, ok, err)
	}
	check(t, s.FinishRecording(ctx, second.ID, RecordingFailed, "worker gone"))
	if r := must[Recording](t)(s.Recording(ctx, second.ID)); r.Status != RecordingFailed || r.Error != "worker gone" {
		t.Errorf("FinishRecording: %#v", r)
	}
	if _, ok, _ := s.ClaimRecording(ctx); ok {
		t.Error("ClaimRecording: a recording left after all were claimed or cancelled")
	}
}

// A second Open finds the schema in place and the rows still there.
func TestOpen_Reopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(t.Context(), dir)
	check(t, err)
	song := must[Song](t)(s.CreateSong(t.Context(), ""))
	check(t, s.SetTitle(t.Context(), song.ID, "Kaffee um vier"))
	check(t, s.Close())
	s, err = Open(t.Context(), dir)
	check(t, err)
	t.Cleanup(func() { _ = s.Close() })
	got, err := s.Songs(t.Context())
	if err != nil || len(got) != 1 || got[0].Title != "Kaffee um vier" {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestOpen_Unwritable(t *testing.T) {
	// A data directory below a regular file cannot be created.
	file := filepath.Join(t.TempDir(), "file")
	check(t, os.WriteFile(file, nil, 0o600))
	s, err := Open(t.Context(), filepath.Join(file, "sub"))
	if err == nil {
		_ = s.Close()
		t.Fatal("Open below a regular file: no error")
	}
}

func TestClosed(t *testing.T) {
	s := open(t)
	_ = s.Close()
	ctx := t.Context()
	for name, err := range map[string]error{
		"Songs":            func() error { _, err := s.Songs(ctx); return err }(),
		"CreateSong":       func() error { _, err := s.CreateSong(ctx, "x"); return err }(),
		"Artists":          func() error { _, err := s.Artists(ctx); return err }(),
		"AddLyrics":        func() error { _, err := s.AddLyrics(ctx, "x", "x", ""); return err }(),
		"AddStyle":         func() error { _, err := s.AddStyle(ctx, Style{SongID: "x"}); return err }(),
		"AddItem":          func() error { _, err := s.AddItem(ctx, Item{SongID: "x"}); return err }(),
		"AddRecording":     func() error { _, err := s.AddRecording(ctx, "x", "", "", nil); return err }(),
		"AddRetake":        func() error { _, err := s.AddRetake(ctx, "x", "", "", "y", 1, nil); return err }(),
		"ClaimAlign":       func() error { _, _, err := s.ClaimAlign(ctx); return err }(),
		"QueueAlign":       s.QueueAlign(ctx, "x"),
		"RequeueAligns":    s.RequeueAligns(ctx),
		"SetLines":         s.SetLines(ctx, "x", nil, 0, 0),
		"FailAlign":        s.FailAlign(ctx, "x"),
		"SetReasons":       s.SetReasons(ctx, map[string]string{"x": "y"}),
		"ClaimRecording":   func() error { _, _, err := s.ClaimRecording(ctx); return err }(),
		"RunningRecording": func() error { _, err := s.RunningRecordings(ctx); return err }(),
		"CancelRecordings": func() error { _, err := s.CancelRecordings(ctx, "x"); return err }(),
		"Thread":           func() error { _, err := s.Thread(ctx, "x"); return err }(),
		"AddExclusion":     func() error { _, err := s.AddExclusion(ctx, "", "x"); return err }(),
		"Artist":           func() error { _, err := s.Artist(ctx, "x"); return err }(),
		"ArtistPage":       func() error { _, err := s.ArtistPage(ctx, "x"); return err }(),
		"Albums":           func() error { _, err := s.Albums(ctx, "x"); return err }(),
		"AddCover":         func() error { _, err := s.AddCover(ctx, Cover{SongID: "x"}); return err }(),
		"Cover":            func() error { _, err := s.Cover(ctx, "x"); return err }(),
		"ClaimCover":       func() error { _, _, err := s.ClaimCover(ctx); return err }(),
		"CancelCovers":     func() error { _, err := s.CancelCovers(ctx, "x"); return err }(),
		"CoverFiles":       func() error { _, err := s.CoverFiles(ctx, "x"); return err }(),
		"AddTune":          func() error { _, err := s.AddTune(ctx, Tune{SongID: "x"}); return err }(),
		"Tune":             func() error { _, err := s.Tune(ctx, "x"); return err }(),
		"Tunes":            func() error { _, err := s.Tunes(ctx, "x"); return err }(),
		"ListeningTunes":   func() error { _, err := s.ListeningTunes(ctx); return err }(),
		"FinishTune":       s.FinishTune(ctx, Tune{ID: "x"}),
		"FailTune":         s.FailTune(ctx, "x", ""),
		"CancelTunes":      func() error { _, err := s.CancelTunes(ctx, "x", ""); return err }(),
		"SetTuneOctaves":   s.SetTuneOctaves(ctx, "x", "y", 1),
		"UseTune":          s.UseTune(ctx, "x", "y"),
		"UseNoTune":        s.UseNoTune(ctx, "x"),
		"TuneFiles":        func() error { _, err := s.TuneFiles(ctx, "x"); return err }(),
		"AddSheet":         func() error { _, err := s.AddSheet(ctx, Sheet{}); return err }(),
		"Sheet":            func() error { _, err := s.Sheet(ctx, "x"); return err }(),
		"SavedSheets":      func() error { _, err := s.SavedSheets(ctx); return err }(),
		"UpdateArtist":     s.UpdateArtist(ctx, Artist{ID: "x"}),
		"SetAlbum":         s.SetAlbum(ctx, "x", "y"),
		"UseCover":         s.UseCover(ctx, "x", "y"),
		"RequeueCovers":    s.RequeueCovers(ctx),
		"UpdateCover":      s.UpdateCover(ctx, Cover{ID: "x"}),
		"SaveSheet":        s.SaveSheet(ctx, "x", true),
		"DeleteSong":       s.DeleteSong(ctx, "x"),
		"AddRun":           s.AddRun(ctx, Run{}),
		"UseLyrics":        s.UseLyrics(ctx, "x", "y"),
		"SetArtist":        s.SetArtist(ctx, "x", "y"),
		"FinishRecording":  s.FinishRecording(ctx, "x", RecordingDone, ""),
	} {
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s on a closed store: %v, want a database error", name, err)
		}
	}
}
