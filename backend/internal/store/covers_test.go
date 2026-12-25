package store

import (
	"errors"
	"slices"
	"testing"
)

func TestCovers(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))

	if _, ok, err := s.ClaimCover(ctx); ok || err != nil {
		t.Fatalf("ClaimCover on an empty queue: %v, %v", ok, err)
	}
	if _, err := s.AddCover(ctx, Cover{SongID: "nope", Prompt: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddCover for an unknown song: %v, want ErrNotFound", err)
	}

	// What the caller says about the outcome is not taken: the store queues a picture nobody has made yet.
	first := must[Cover](t)(s.AddCover(ctx, Cover{ID: "mine", SongID: song.ID, Summary: "Nebel über Gleisen", Prompt: "fog over rails",
		Lettering: "NACHTZUG", Model: "img-1", Status: CoverDone, File: "x.png", Read: "x", Error: "x", CostNanoUSD: 5}))
	if first.ID == "mine" || len(first.ID) != 32 || first.Status != CoverQueued || first.Hue != -1 || first.File != "" ||
		first.HasImage || first.Read != "" || first.Error != "" || first.CostNanoUSD != 0 || first.CreatedAt.IsZero() {
		t.Fatalf("AddCover: %#v, want a queued cover with nothing found out yet", first)
	}
	if got := must[Cover](t)(s.Cover(ctx, first.ID)); got != first {
		t.Fatalf("Cover: got %#v, want %#v", got, first)
	}
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.CoverID != "" {
		t.Fatalf("a new cover became current: %#v", got)
	}
	second := must[Cover](t)(s.AddCover(ctx, Cover{SongID: other.ID, Prompt: "sun"}))
	third := must[Cover](t)(s.AddCover(ctx, Cover{SongID: song.ID, BaseID: first.ID, Prompt: "fog, closer"}))
	if third.BaseID != first.ID {
		t.Errorf("BaseID: %q, want %q", third.BaseID, first.ID)
	}

	got, ok, err := s.ClaimCover(ctx)
	if err != nil || !ok || got.ID != first.ID || got.Status != CoverRunning || got.Prompt != "fog over rails" || got.Lettering != "NACHTZUG" {
		t.Fatalf("ClaimCover: %#v, %v, %v, want the oldest, running", got, ok, err)
	}

	// A restart lost the work in flight: the running cover waits again, ahead of the younger ones.
	check(t, s.RequeueCovers(ctx))
	if c := must[Cover](t)(s.Cover(ctx, first.ID)); c.Status != CoverQueued {
		t.Fatalf("RequeueCovers: %#v, want queued", c)
	}
	if c := must[Cover](t)(s.Cover(ctx, second.ID)); c.Status != CoverQueued {
		t.Fatalf("RequeueCovers touched a queued cover: %#v", c)
	}
	got, ok, err = s.ClaimCover(ctx)
	if err != nil || !ok || got.ID != first.ID {
		t.Fatalf("ClaimCover after the requeue: %#v, %v, %v, want the first again", got, ok, err)
	}

	got.Status, got.File, got.Read, got.Hue, got.Model, got.CostNanoUSD, got.Error = CoverDone, "c1.png", "NACHTZUG", 210, "img-2", 40_000_000, ""
	check(t, s.UpdateCover(ctx, got))
	done := must[Cover](t)(s.Cover(ctx, first.ID))
	if done.Status != CoverDone || done.File != "c1.png" || !done.HasImage || done.Read != "NACHTZUG" || done.Hue != 210 ||
		done.Model != "img-2" || done.CostNanoUSD != 40_000_000 || done.Summary != "Nebel über Gleisen" {
		t.Errorf("UpdateCover: %#v", done)
	}
	if err := s.UpdateCover(ctx, Cover{ID: "nope", Status: CoverDone}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateCover for an unknown id: %v, want ErrNotFound", err)
	}
	if _, err := s.Cover(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Cover for an unknown id: %v, want ErrNotFound", err)
	}

	check(t, s.UseCover(ctx, song.ID, first.ID))
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.CoverID != first.ID {
		t.Errorf("UseCover: %#v", got)
	}
	if err := s.UseCover(ctx, other.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("UseCover with another song's cover: %v, want ErrNotFound", err)
	}
	if err := s.UseCover(ctx, song.ID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("UseCover with an unknown cover: %v, want ErrNotFound", err)
	}

	// The thread shows the song's covers in the order made.
	fourth := must[Cover](t)(s.AddCover(ctx, Cover{SongID: song.ID, Prompt: "fog, wider"}))
	running, ok, err := s.ClaimCover(ctx)
	if err != nil || !ok || running.ID != second.ID {
		t.Fatalf("ClaimCover: %#v, %v, %v, want the other song's", running, ok, err)
	}
	running, ok, err = s.ClaimCover(ctx)
	if err != nil || !ok || running.ID != third.ID {
		t.Fatalf("ClaimCover: %#v, %v, %v, want the third", running, ok, err)
	}
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Covers) != 3 || th.Covers[0] != done || th.Covers[1].ID != third.ID || th.Covers[2].ID != fourth.ID {
		t.Fatalf("Thread covers: %#v, want the song's three in the order made", th.Covers)
	}
	if empty := must[Thread](t)(s.Thread(ctx, must[Song](t)(s.CreateSong(ctx, "")).ID)); empty.Covers == nil || len(empty.Covers) != 0 ||
		empty.Sheets == nil || len(empty.Sheets) != 0 {
		t.Errorf("Thread of a new song: covers %#v, sheets %#v, want empty, non-nil lists", empty.Covers, empty.Sheets)
	}

	// Cancelling returns what was open, as it was, and leaves the finished cover and the other song's alone.
	cancelled := must[[]Cover](t)(s.CancelCovers(ctx, song.ID))
	if len(cancelled) != 2 || cancelled[0].ID != third.ID || cancelled[0].Status != CoverRunning ||
		cancelled[1].ID != fourth.ID || cancelled[1].Status != CoverQueued {
		t.Fatalf("CancelCovers: %#v, want the song's running and queued covers", cancelled)
	}
	if again := must[[]Cover](t)(s.CancelCovers(ctx, song.ID)); again == nil || len(again) != 0 {
		t.Errorf("CancelCovers twice: %#v, want an empty, non-nil list", again)
	}
	if c := must[Cover](t)(s.Cover(ctx, first.ID)); c.Status != CoverDone {
		t.Errorf("CancelCovers changed a finished cover: %#v", c)
	}
	if c := must[Cover](t)(s.Cover(ctx, second.ID)); c.Status != CoverRunning {
		t.Errorf("CancelCovers changed another song's cover: %#v", c)
	}

	// The job that notices the cancel late cannot bring the cover back.
	running.Status, running.File, running.Hue = CoverDone, "c3.png", 12
	if err := s.UpdateCover(ctx, running); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateCover of a cancelled cover: %v, want ErrNotFound", err)
	}
	if c := must[Cover](t)(s.Cover(ctx, third.ID)); c.Status != CoverCancelled || c.File != "" || c.Hue != -1 {
		t.Errorf("a cancelled cover was revived: %#v", c)
	}
	// A restart does not queue it again either.
	check(t, s.RequeueCovers(ctx))
	if c := must[Cover](t)(s.Cover(ctx, third.ID)); c.Status != CoverCancelled {
		t.Errorf("RequeueCovers revived a cancelled cover: %#v", c)
	}

	// A failed cover with a file half written still names it for removal.
	check(t, s.UpdateCover(ctx, Cover{ID: second.ID, Status: CoverFailed, File: "other.png", Hue: -1, Error: "no credit"}))
	if c := must[Cover](t)(s.Cover(ctx, second.ID)); c.Status != CoverFailed || c.Error != "no credit" {
		t.Errorf("UpdateCover failed: %#v", c)
	}
	late := must[Cover](t)(s.AddCover(ctx, Cover{SongID: song.ID, Prompt: "fog, again"}))
	late.Status, late.File = CoverFailed, "c5.png"
	check(t, s.UpdateCover(ctx, late))
	files := must[[]string](t)(s.CoverFiles(ctx, song.ID))
	slices.Sort(files)
	if !slices.Equal(files, []string{"c1.png", "c5.png"}) {
		t.Errorf("CoverFiles: %#v, want the song's two", files)
	}
	if none := must[[]string](t)(s.CoverFiles(ctx, "nope")); none == nil || len(none) != 0 {
		t.Errorf("CoverFiles of an unknown song: %#v, want an empty, non-nil list", none)
	}

	// Deleting the song takes its covers with it, and no one else's.
	check(t, s.DeleteSong(ctx, song.ID))
	var n int
	check(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM covers WHERE song_id = ?`, song.ID).Scan(&n))
	if n != 0 {
		t.Errorf("covers: %d rows left after the song was deleted", n)
	}
	if _, err := s.Cover(ctx, second.ID); err != nil {
		t.Errorf("the other song's cover after the delete: %v", err)
	}
}
