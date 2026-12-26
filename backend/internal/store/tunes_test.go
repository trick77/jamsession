package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

const score = "X:1\nT:Melody\nM:4/4\nQ:1/4=84\nK:Am\nA2 c2 e4|"

func TestTunes(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))

	if _, err := s.AddTune(ctx, Tune{SongID: "nope", Name: "x.mp3"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddTune for an unknown song: %v, want ErrNotFound", err)
	}

	// What the caller says about the outcome is not taken, the id its file lies under is.
	id := NewID()
	first := must[Tune](t)(s.AddTune(ctx, Tune{ID: id, SongID: song.ID, Name: "Autobahn.mp3", File: "tunes/1.mp3",
		Status: TuneReady, Score: "x", HasScore: true, BPM: 1, Keyscale: "x", Beats: 1, Seconds: 1, Octaves: 1, Error: "x"}))
	if want := (Tune{ID: id, SongID: song.ID, Name: "Autobahn.mp3", File: "tunes/1.mp3", Status: TuneListening,
		CreatedAt: first.CreatedAt}); first != want || first.CreatedAt.IsZero() {
		t.Fatalf("AddTune: %#v, want a tune with nothing heard yet", first)
	}
	if got := must[Tune](t)(s.Tune(ctx, id)); got != first {
		t.Fatalf("Tune: got %#v, want %#v", got, first)
	}
	if _, err := s.Tune(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Tune for an unknown id: %v, want ErrNotFound", err)
	}
	foreign := must[Tune](t)(s.AddTune(ctx, Tune{SongID: other.ID, Name: "other.wav", File: "tunes/2.wav"}))
	if len(foreign.ID) != 32 {
		t.Errorf("AddTune without an id: %q, want one drawn", foreign.ID)
	}
	second := must[Tune](t)(s.AddTune(ctx, Tune{SongID: song.ID, Name: "Live.flac", File: "tunes/3.flac"}))
	if all := must[[]Tune](t)(s.ListeningTunes(ctx)); len(all) != 3 || all[0] != first || all[1] != foreign || all[2] != second {
		t.Errorf("ListeningTunes: %#v, want every song's, oldest first", all)
	}
	if err := s.UseTune(ctx, song.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("UseTune while it is listened to: %v, want ErrNotFound", err)
	}

	// A tune that is ready becomes the song's, the next one takes its place.
	heard := Tune{ID: first.ID, Score: score, BPM: 84, Keyscale: "A minor", Beats: 4, Seconds: 201.5}
	check(t, s.FinishTune(ctx, heard))
	done := must[Tune](t)(s.Tune(ctx, first.ID))
	if done.Status != TuneReady || done.File != "" || done.Score != score || !done.HasScore || done.BPM != 84 ||
		done.Keyscale != "A minor" || done.Beats != 4 || done.Seconds != 201.5 || done.Name != "Autobahn.mp3" {
		t.Errorf("FinishTune: %#v", done)
	}
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.TuneID != first.ID {
		t.Errorf("the first tune did not become the song's: %#v", got)
	}
	if got := must[Song](t)(s.Song(ctx, other.ID)); got.TuneID != "" {
		t.Errorf("the other song got the tune: %#v", got)
	}
	check(t, s.FinishTune(ctx, Tune{ID: second.ID, Score: score}))
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.TuneID != second.ID {
		t.Errorf("the later tune did not take over: %#v", got)
	}
	for name, err := range map[string]error{
		"FinishTune twice":      s.FinishTune(ctx, heard),
		"FinishTune unknown":    s.FinishTune(ctx, Tune{ID: "nope"}),
		"FailTune when ready":   s.FailTune(ctx, first.ID, "late"),
		"FailTune unknown":      s.FailTune(ctx, "nope", "x"),
		"UseTune of another":    s.UseTune(ctx, other.ID, first.ID),
		"UseTune unknown":       s.UseTune(ctx, song.ID, "nope"),
		"UseNoTune unknown":     s.UseNoTune(ctx, "nope"),
		"SetTuneOctaves other":  s.SetTuneOctaves(ctx, other.ID, first.ID, 1),
		"SetTuneOctaves absent": s.SetTuneOctaves(ctx, song.ID, "nope", 1),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}

	check(t, s.UseTune(ctx, song.ID, first.ID))
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.TuneID != first.ID {
		t.Errorf("UseTune: %#v", got)
	}
	check(t, s.UseNoTune(ctx, song.ID))
	check(t, s.UseNoTune(ctx, song.ID)) // taking off what is off is no error
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.TuneID != "" {
		t.Errorf("UseNoTune: %#v", got)
	}

	check(t, s.SetTuneOctaves(ctx, song.ID, first.ID, -2))
	if got := must[Tune](t)(s.Tune(ctx, first.ID)); got.Octaves != -2 {
		t.Errorf("SetTuneOctaves: %#v", got)
	}
	if err := s.SetTuneOctaves(ctx, song.ID, first.ID, 3); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("SetTuneOctaves by three: %v, want it refused by the table", err)
	}

	// Cancelling returns what was open, as it was, and leaves the ready tunes and the other song's alone.
	third := must[Tune](t)(s.AddTune(ctx, Tune{SongID: song.ID, Name: "Demo.m4a", File: "tunes/4.m4a"}))
	if files := must[[]string](t)(s.TuneFiles(ctx, song.ID)); !slices.Equal(files, []string{"tunes/4.m4a"}) {
		t.Errorf("TuneFiles: %#v, want the one still listened to", files)
	}
	// Named, only that one, and only where it belongs.
	for name, id := range map[string]string{"another song's": foreign.ID, "a ready one": first.ID, "unknown": "nope"} {
		if got := must[[]Tune](t)(s.CancelTunes(ctx, song.ID, id)); len(got) != 0 {
			t.Errorf("CancelTunes naming %s: %#v, want none", name, got)
		}
	}
	fourth := must[Tune](t)(s.AddTune(ctx, Tune{SongID: song.ID, Name: "Two.m4a", File: "tunes/5.m4a"}))
	if got := must[[]Tune](t)(s.CancelTunes(ctx, song.ID, fourth.ID)); len(got) != 1 || got[0] != fourth {
		t.Fatalf("CancelTunes by id: %#v, want the one named", got)
	}
	if cancelled := must[[]Tune](t)(s.CancelTunes(ctx, song.ID, "")); len(cancelled) != 1 || cancelled[0] != third {
		t.Fatalf("CancelTunes: %#v, want the open one", cancelled)
	}
	if again := must[[]Tune](t)(s.CancelTunes(ctx, song.ID, "")); again == nil || len(again) != 0 {
		t.Errorf("CancelTunes twice: %#v, want an empty, non-nil list", again)
	}
	if got := must[Tune](t)(s.Tune(ctx, third.ID)); got.Status != TuneCancelled || got.File != "" || got.Error != "" {
		t.Errorf("a cancelled tune: %#v", got)
	}
	// The listening that notices the cancel late cannot bring the tune back.
	if err := s.FinishTune(ctx, Tune{ID: third.ID, Score: score}); !errors.Is(err, ErrNotFound) {
		t.Errorf("FinishTune of a cancelled tune: %v, want ErrNotFound", err)
	}
	if got := must[Tune](t)(s.Tune(ctx, foreign.ID)); got != foreign {
		t.Errorf("CancelTunes changed another song's tune: %#v", got)
	}

	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Tunes) != 4 || th.Tunes[0].ID != first.ID || th.Tunes[1].ID != second.ID || th.Tunes[2].ID != third.ID ||
		th.Tunes[3].ID != fourth.ID {
		t.Errorf("Thread tunes: %#v, want the song's four in the order dropped", th.Tunes)
	}
	if empty := must[Thread](t)(s.Thread(ctx, must[Song](t)(s.CreateSong(ctx, "")).ID)); empty.Tunes == nil || len(empty.Tunes) != 0 {
		t.Errorf("Thread of a new song: tunes %#v, want an empty, non-nil list", empty.Tunes)
	}
	sent, err := json.Marshal(done)
	check(t, err)
	if strings.Contains(string(sent), "X:1") || !strings.Contains(string(sent), `"hasScore":true`) {
		t.Errorf("a tune as sent: %s, want no score, only that there is one", sent)
	}

	// Deleting the song takes its tunes with it, and no one else's.
	check(t, s.DeleteSong(ctx, song.ID))
	if left := must[[]Tune](t)(s.Tunes(ctx, song.ID)); len(left) != 0 {
		t.Errorf("tunes left after the song was deleted: %#v", left)
	}
	if files := must[[]string](t)(s.TuneFiles(ctx, other.ID)); !slices.Equal(files, []string{"tunes/2.wav"}) {
		t.Errorf("the other song's files after the delete: %#v", files)
	}
}

// A recording follows the song's tune, and waits for one still listened to without holding up the others.
func TestRecordings_Tune(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))
	record := func(songID string) Recording {
		t.Helper()
		r := must[Recording](t)(s.AddRecording(ctx, songID, "l", "s", []int64{1}))
		if got := must[Recording](t)(s.Recording(ctx, r.ID)); got.TuneID != r.TuneID {
			t.Fatalf("recording stored with tune %q, returned with %q", got.TuneID, r.TuneID)
		}
		return r
	}
	claim := func(want string) {
		t.Helper()
		got, ok, err := s.ClaimRecording(ctx)
		if err != nil || ok != (want != "") || got.ID != want {
			t.Fatalf("ClaimRecording: %q, %v, %v, want %q", got.ID, ok, err, want)
		}
	}

	before := record(song.ID)
	tune := must[Tune](t)(s.AddTune(ctx, Tune{SongID: song.ID, File: "a"}))
	waiting := record(song.ID)
	free := record(other.ID)
	if before.TuneID != "" || waiting.TuneID != tune.ID || free.TuneID != "" {
		t.Fatalf("tunes: %q, %q, %q, want only the one recorded after the drop to have it", before.TuneID, waiting.TuneID, free.TuneID)
	}
	claim(before.ID)
	claim(free.ID)
	claim("")
	check(t, s.FinishTune(ctx, Tune{ID: tune.ID, Score: score}))
	claim(waiting.ID)

	// With a current tune, one dropped later holds nothing up.
	later := must[Tune](t)(s.AddTune(ctx, Tune{SongID: song.ID, File: "b"}))
	current := record(song.ID)
	if current.TuneID != tune.ID {
		t.Errorf("recording follows %q, want the current tune %q", current.TuneID, tune.ID)
	}
	// The octaves are taken when the recording starts, and stay as they were then.
	check(t, s.SetTuneOctaves(ctx, song.ID, tune.ID, 1))
	claim(current.ID)
	check(t, s.SetTuneOctaves(ctx, song.ID, tune.ID, -1))
	if got := must[Recording](t)(s.Recording(ctx, current.ID)); got.TuneOctaves != 1 {
		t.Errorf("octaves of the recording: %d, want the 1 it started with", got.TuneOctaves)
	}

	// Taken off, recordings go without; a retake keeps to what its take followed.
	check(t, s.FailTune(ctx, later.ID, "no melody"))
	if got := must[Tune](t)(s.Tune(ctx, later.ID)); got.Status != TuneFailed || got.Error != "no melody" || got.File != "" {
		t.Errorf("FailTune: %#v", got)
	}
	check(t, s.UseNoTune(ctx, song.ID))
	if r := record(song.ID); r.TuneID != "" {
		t.Errorf("recording follows %q after the tune was taken off", r.TuneID)
	} else {
		claim(r.ID)
	}
	re := must[Recording](t)(s.AddRetake(ctx, song.ID, "l", "s", current.Takes[0].ID, 10, []int64{1}))
	if re.TuneID != tune.ID {
		t.Errorf("retake follows %q, want its take's tune %q", re.TuneID, tune.ID)
	}
	claim(re.ID)
	if got := must[Recording](t)(s.Recording(ctx, re.ID)); re.TuneOctaves != 1 || got.TuneOctaves != 1 {
		t.Errorf("octaves of the retake: %d, then %d, want its take's 1", re.TuneOctaves, got.TuneOctaves)
	}

	// A listening that fails or is cancelled lets the recording go without the tune.
	ends := map[string]func(Tune) error{
		"failed":    func(t Tune) error { return s.FailTune(ctx, t.ID, "x") },
		"cancelled": func(t Tune) error { _, err := s.CancelTunes(ctx, t.SongID, t.ID); return err },
	}
	for name, end := range ends {
		tune := must[Tune](t)(s.AddTune(ctx, Tune{SongID: other.ID, File: "c"}))
		r := record(other.ID)
		if r.TuneID != tune.ID {
			t.Fatalf("%s: recording follows %q, want %q", name, r.TuneID, tune.ID)
		}
		claim("")
		check(t, end(tune))
		claim(r.ID)
		if got := must[Recording](t)(s.Recording(ctx, r.ID)); got.TuneID != "" {
			t.Errorf("%s: recording still follows %q", name, got.TuneID)
		}
	}

	// With an older drop heard meanwhile, it follows that one, as the song does.
	for name, end := range ends {
		song := must[Song](t)(s.CreateSong(ctx, ""))
		older := must[Tune](t)(s.AddTune(ctx, Tune{SongID: song.ID, File: "d"}))
		newer := must[Tune](t)(s.AddTune(ctx, Tune{SongID: song.ID, File: "e"}))
		r := record(song.ID)
		if r.TuneID != newer.ID {
			t.Fatalf("%s: recording follows %q, want the newest drop %q", name, r.TuneID, newer.ID)
		}
		check(t, s.FinishTune(ctx, Tune{ID: older.ID, Score: score}))
		check(t, s.SetTuneOctaves(ctx, song.ID, older.ID, 1))
		claim("")
		check(t, end(newer))
		claim(r.ID)
		if got := must[Recording](t)(s.Recording(ctx, r.ID)); got.TuneID != older.ID || got.TuneOctaves != 1 {
			t.Errorf("%s: recording follows %q by %d octaves, want the song's %q by 1", name, got.TuneID, got.TuneOctaves, older.ID)
		}
	}
}
