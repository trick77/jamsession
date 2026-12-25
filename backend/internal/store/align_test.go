package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/trick77/ship/kit/migrate"
	"github.com/trick77/ship/kit/sqlitex"
)

// withAudio marks a take as fetched, the way the poller does.
func withAudio(t *testing.T, s *Store, take Take, name string) {
	t.Helper()
	take.Status, take.Audio = TakeDone, name
	check(t, s.UpdateTake(t.Context(), take))
}

func alignOf(t *testing.T, s *Store, id string) string {
	t.Helper()
	return must[Take](t)(s.Take(t.Context(), id)).Align
}

var sung = []Line{
	{Index: 1, Text: "Der letzte Zug", Section: "Verse 1", State: LineSure, Start: 12.5, End: 15.25},
	{Index: 2, Text: "(nach Chur)", Section: "Verse 1", Backing: true, State: LineUnsure, Start: 15.25, End: 17},
	{Index: 4, Text: "Niemand steigt ein", Section: "Chorus", State: LineUnsung},
}

func TestAlign_Queue(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	// Two recordings: the takes of one share a stamp, and the order asked for is that of the takes, not of the asking.
	older := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1, 2})).Takes
	newer := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{3})).Takes
	silent, first, last := older[0], older[1], newer[0]
	if silent.Align != AlignNone || silent.Lines == nil || silent.Fidelity != -1 || silent.Extra != -1 {
		t.Errorf("a new take: %#v, want no listening asked, no lines, shares unknown", silent)
	}

	if _, ok, err := s.ClaimAlign(ctx); ok || err != nil {
		t.Fatalf("ClaimAlign with nothing asked: %v, %v", ok, err)
	}
	withAudio(t, s, first, "first.mp3")
	withAudio(t, s, last, "last.mp3")
	check(t, s.QueueAlign(ctx, last.ID))
	check(t, s.QueueAlign(ctx, silent.ID))
	check(t, s.QueueAlign(ctx, first.ID))

	got, ok, err := s.ClaimAlign(ctx)
	if err != nil || !ok || got.ID != first.ID || got.Align != AlignRunning || got.Audio != "first.mp3" {
		t.Fatalf("ClaimAlign: %#v, %v, %v, want the oldest take with audio, running", got, ok, err)
	}
	// Asking again changes neither a running nor, later, a done one.
	check(t, s.QueueAlign(ctx, first.ID))
	if a := alignOf(t, s, first.ID); a != AlignRunning {
		t.Errorf("QueueAlign on a running take: %q", a)
	}
	got, ok, err = s.ClaimAlign(ctx)
	if err != nil || !ok || got.ID != last.ID {
		t.Fatalf("second ClaimAlign: %#v, %v, %v, want the newer take", got, ok, err)
	}
	if _, ok, err := s.ClaimAlign(ctx); ok || err != nil {
		t.Fatalf("ClaimAlign with only a take without audio queued: %v, %v", ok, err)
	}
	if a := alignOf(t, s, silent.ID); a != AlignQueued {
		t.Errorf("the take without audio: %q, want it still queued", a)
	}

	// After a restart the running ones wait again, oldest first; the queued one stays queued.
	check(t, s.RequeueAligns(ctx))
	if a, b, c := alignOf(t, s, first.ID), alignOf(t, s, last.ID), alignOf(t, s, silent.ID); a != AlignQueued || b != AlignQueued || c != AlignQueued {
		t.Fatalf("RequeueAligns: %q, %q, %q, want all queued", a, b, c)
	}
	if got, ok, err = s.ClaimAlign(ctx); err != nil || !ok || got.ID != first.ID {
		t.Fatalf("ClaimAlign after the requeue: %#v, %v, %v", got, ok, err)
	}

	check(t, s.SetLines(ctx, first.ID, sung, 0.75, 0.125))
	check(t, s.QueueAlign(ctx, first.ID))
	check(t, s.RequeueAligns(ctx))
	done := must[Take](t)(s.Take(ctx, first.ID))
	if done.Align != AlignDone || !reflect.DeepEqual(done.Lines, sung) || done.Fidelity != 0.75 || done.Extra != 0.125 {
		t.Errorf("after SetLines, QueueAlign and RequeueAligns: %#v, want it done with its lines", done)
	}

	// A failed one may be asked for again, and gets its turn.
	if got, ok, err = s.ClaimAlign(ctx); err != nil || !ok || got.ID != last.ID {
		t.Fatalf("ClaimAlign: %#v, %v, %v, want the newer take", got, ok, err)
	}
	check(t, s.FailAlign(ctx, last.ID))
	if a := alignOf(t, s, last.ID); a != AlignFailed {
		t.Errorf("FailAlign: %q", a)
	}
	if _, ok, err := s.ClaimAlign(ctx); ok || err != nil {
		t.Fatalf("ClaimAlign after the failure: %v, %v, want a failed take left alone", ok, err)
	}
	check(t, s.QueueAlign(ctx, last.ID))
	if got, ok, err = s.ClaimAlign(ctx); err != nil || !ok || got.ID != last.ID {
		t.Fatalf("ClaimAlign after asking again: %#v, %v, %v", got, ok, err)
	}

	for name, err := range map[string]error{
		"QueueAlign": s.QueueAlign(ctx, "nope"),
		"SetLines":   s.SetLines(ctx, "nope", sung, 1, 0),
		"FailAlign":  s.FailAlign(ctx, "nope"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s for an unknown take: %v, want ErrNotFound", name, err)
		}
	}
}

// The poller writes a take it read before the listening finished; the lines must survive that.
func TestUpdateTake_KeepsLines(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	stale := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1})).Takes[0]
	check(t, s.SetLines(ctx, stale.ID, sung, 0.5, 0.25))

	stale.Status, stale.Audio, stale.Seconds = TakeDone, "a.mp3", 181.5
	check(t, s.UpdateTake(ctx, stale))
	got := must[Take](t)(s.Take(ctx, stale.ID))
	if got.Align != AlignDone || !reflect.DeepEqual(got.Lines, sung) || got.Fidelity != 0.5 || got.Extra != 0.25 {
		t.Errorf("UpdateTake after SetLines: %#v, want the lines and shares kept", got)
	}
	if got.Status != TakeDone || got.Seconds != 181.5 || !got.HasAudio {
		t.Errorf("UpdateTake after SetLines: %#v, want the worker's report stored", got)
	}

	// No lines found is an empty list, not a missing one.
	check(t, s.SetLines(ctx, stale.ID, nil, 0, 0))
	if got = must[Take](t)(s.Take(ctx, stale.ID)); got.Lines == nil || len(got.Lines) != 0 || got.Fidelity != 0 || got.Align != AlignDone {
		t.Errorf("SetLines without lines: %#v", got)
	}
}

func TestThread_Lines(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	takes := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1, 2})).Takes
	check(t, s.SetLines(ctx, takes[0].ID, sung, 0.75, 0))

	th := must[Thread](t)(s.Thread(ctx, song.ID))
	got := th.Recordings[0].Takes
	if !reflect.DeepEqual(got[0].Lines, sung) {
		t.Errorf("lines: %#v, want them as stored, in order", got[0].Lines)
	}
	if got[1].Lines == nil || len(got[1].Lines) != 0 {
		t.Errorf("a take without lines: %#v, want an empty, non-nil list", got[1].Lines)
	}
	out, err := json.Marshal(got[1])
	check(t, err)
	if !strings.Contains(string(out), `"lines":[]`) || !strings.Contains(string(out), `"align":""`) || !strings.Contains(string(out), `"fidelity":-1`) {
		t.Errorf("a take without lines as JSON: %s", out)
	}
	if out, err = json.Marshal(got[0]); err != nil || !strings.Contains(string(out), `"lines":[{"index":1,"text":"Der letzte Zug"`) {
		t.Errorf("a take with lines as JSON: %s, %v", out, err)
	}
}

func TestSetReasons(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	takes := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1, 2, 3})).Takes
	check(t, s.SetReasons(ctx, map[string]string{takes[2].ID: "alt"}))
	check(t, s.SetReasons(ctx, nil))

	// A take that went with its song does not keep the others from their reasons.
	check(t, s.SetReasons(ctx, map[string]string{takes[0].ID: "singt den ganzen Text", takes[1].ID: "lässt den Refrain aus", "nope": "x"}))
	for i, want := range []string{"singt den ganzen Text", "lässt den Refrain aus", "alt"} {
		if got := must[Take](t)(s.Take(ctx, takes[i].ID)).Reason; got != want {
			t.Errorf("take %d: reason %q, want %q", i, got, want)
		}
	}
}

func TestAddRetake(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))
	plain := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1}))
	source := plain.Takes[0]

	re := must[Recording](t)(s.AddRetake(ctx, song.ID, "l2", "s", source.ID, 42.5, []int64{7, 8}))
	if re.SourceTakeID != source.ID || re.KeepSeconds != 42.5 || re.Status != RecordingQueued || len(re.Takes) != 2 {
		t.Fatalf("AddRetake: %#v", re)
	}
	if got := must[Recording](t)(s.Recording(ctx, re.ID)); !reflect.DeepEqual(got, re) {
		t.Errorf("Recording: got %#v, want what AddRetake returned: %#v", got, re)
	}
	if got := must[Recording](t)(s.Recording(ctx, plain.ID)); got.SourceTakeID != "" || got.KeepSeconds != 0 || !reflect.DeepEqual(got, plain) {
		t.Errorf("a recording from scratch: %#v, want no source and what AddRecording returned", got)
	}
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Recordings) != 2 || th.Recordings[1].SourceTakeID != source.ID || th.Recordings[1].KeepSeconds != 42.5 {
		t.Errorf("thread: %#v", th.Recordings)
	}

	// The source must be one of the song's own takes, and nothing is queued when it is not.
	for name, err := range map[string]error{
		"another song's take": func() error { _, err := s.AddRetake(ctx, other.ID, "l", "s", source.ID, 10, []int64{1}); return err }(),
		"an unknown take":     func() error { _, err := s.AddRetake(ctx, song.ID, "l", "s", "nope", 10, []int64{1}); return err }(),
		"an unknown song":     func() error { _, err := s.AddRetake(ctx, "nope", "l", "s", source.ID, 10, []int64{1}); return err }(),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("AddRetake from %s: %v, want ErrNotFound", name, err)
		}
	}
	if n := must[int](t)(s.OpenRecordings(ctx)); n != 2 {
		t.Errorf("OpenRecordings: %d, want 2: a refused retake left a recording", n)
	}
}

// Recordings and takes made before the lines and the retake existed read with the new columns' defaults.
func TestOpen_BeforeLines(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", sqlitex.DSN(filepath.Join(dir, "app.db"), "_txlock=immediate"))
	check(t, err)
	t.Cleanup(func() { _ = db.Close() })
	before := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_cover_style_artist.sql"} {
		data, err := migrations.ReadFile("migrations/" + name)
		check(t, err)
		before[name] = &fstest.MapFile{Data: data}
	}
	applied, err := migrate.Up(ctx, db, before, migrate.Options{Dialect: migrate.SQLite})
	if err != nil || len(applied) != 2 {
		t.Fatalf("the first two migrations: %v, %v", applied, err)
	}
	for _, stmt := range []string{
		`INSERT INTO songs (id, created_at, updated_at) VALUES ('s1', 1000, 1000)`,
		`INSERT INTO recordings (id, song_id, lyrics_id, style_id, status, created_at, finished_at) VALUES ('r1', 's1', 'l1', 'st1', 'done', 1000, 2000)`,
		`INSERT INTO takes (id, recording_id, song_id, seed, status, seconds, rating, reason, audio, created_at)
		 VALUES ('t1', 'r1', 's1', 7, 'done', 181.5, 1, 'singt den ganzen Text', 'a.mp3', 1000)`,
	} {
		_, err := db.ExecContext(ctx, stmt)
		check(t, err)
	}
	check(t, db.Close())

	s, err := Open(ctx, dir)
	check(t, err)
	t.Cleanup(func() { _ = s.Close() })
	clock(s)

	rec := must[Thread](t)(s.Thread(ctx, "s1")).Recordings[0]
	if rec.SourceTakeID != "" || rec.KeepSeconds != 0 || rec.Model != "" || rec.Led != "" ||
		rec.Status != RecordingDone || len(rec.Takes) != 1 {
		t.Fatalf("recording: %#v, want its old values, no source, no model and no take it led with", rec)
	}
	take := rec.Takes[0]
	if take.Align != AlignNone || take.Fidelity != -1 || take.Extra != -1 || take.Lines == nil || len(take.Lines) != 0 {
		t.Errorf("take: %#v, want no listening asked, shares unknown, no lines", take)
	}
	if take.Seed != 7 || take.Seconds != 181.5 || take.Rating != 1 || take.Reason != "singt den ganzen Text" || !take.HasAudio {
		t.Errorf("take: %#v, want its old values", take)
	}

	// An old take can be listened to like a new one.
	check(t, s.QueueAlign(ctx, "t1"))
	if got, ok, err := s.ClaimAlign(ctx); err != nil || !ok || got.ID != "t1" {
		t.Fatalf("ClaimAlign: %#v, %v, %v", got, ok, err)
	}
	check(t, s.SetLines(ctx, "t1", sung, 1, 0))
	if got := must[Take](t)(s.Take(ctx, "t1")); !reflect.DeepEqual(got.Lines, sung) {
		t.Errorf("lines: %#v", got.Lines)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE takes SET align = 'later' WHERE id = 't1'`); err == nil {
		t.Error("an unknown align state: no error")
	}
}

// Lines that do not read as JSON are an error, not an empty list: the page would show a take as never sung.
func TestTake_BrokenLines(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	take := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1})).Takes[0]
	_, err := s.db.ExecContext(ctx, `UPDATE takes SET lines = '[{' WHERE id = ?`, take.ID)
	check(t, err)
	if _, err := s.Take(ctx, take.ID); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Take with broken lines: %v, want a decoding error", err)
	}
	if _, err := s.Thread(ctx, song.ID); err == nil {
		t.Error("Thread with broken lines: no error")
	}
}
