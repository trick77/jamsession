package store

import (
	"errors"
	"testing"
)

func TestSetRecordingModel(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	rec := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1}))
	if rec.Model != "" {
		t.Fatalf("a new recording: model %q, want none yet", rec.Model)
	}
	check(t, s.SetRecordingModel(ctx, rec.ID, "ACE Flash v2"))
	if got := must[Recording](t)(s.Recording(ctx, rec.ID)).Model; got != "ACE Flash v2" {
		t.Errorf("Recording: model %q", got)
	}
	if got := must[Thread](t)(s.Thread(ctx, song.ID)).Recordings[0].Model; got != "ACE Flash v2" {
		t.Errorf("Thread: model %q", got)
	}
	// A retake is recorded by a model of its own.
	re := must[Recording](t)(s.AddRetake(ctx, song.ID, "l", "s", rec.Takes[0].ID, 10, []int64{2}))
	if re.Model != "" {
		t.Errorf("a new retake: model %q, want none yet", re.Model)
	}
	if err := s.SetRecordingModel(ctx, "nope", "flash"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetRecordingModel of an unknown recording: %v, want ErrNotFound", err)
	}
}

func TestLeadTake(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))
	first := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1, 2, 3}))
	second := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{4}))
	foreign := must[Recording](t)(s.AddRecording(ctx, other.ID, "l", "s", []int64{5}))
	// state is the song's current take, and the take each of its two recordings led it with.
	state := func() [3]string {
		t.Helper()
		return [3]string{
			must[Song](t)(s.Song(ctx, song.ID)).TakeID,
			must[Recording](t)(s.Recording(ctx, first.ID)).Led,
			must[Recording](t)(s.Recording(ctx, second.ID)).Led,
		}
	}
	a, b, c, d := first.Takes[0].ID, first.Takes[1].ID, first.Takes[2].ID, second.Takes[0].ID

	if first.Led != "" || state() != [3]string{"", "", ""} {
		t.Fatalf("before anything: %v, want no current take and nothing led", state())
	}
	// Nothing to move while the queue picked nothing.
	if moved, err := s.MoveLead(ctx, first.ID, b); moved || err != nil || state() != [3]string{"", "", ""} {
		t.Fatalf("MoveLead with nothing picked: %v, %v, %v", moved, err, state())
	}

	before := must[Song](t)(s.Song(ctx, song.ID)).UpdatedAt
	check(t, s.LeadTake(ctx, first.ID, a))
	if got := state(); got != [3]string{a, a, ""} {
		t.Fatalf("LeadTake: %v, want the take current and remembered as the queue's pick", got)
	}
	if after := must[Song](t)(s.Song(ctx, song.ID)).UpdatedAt; !after.After(before) {
		t.Errorf("LeadTake left the song's change stamp at %v", after)
	}

	// The ranking moves the queue's own pick, and only to another take.
	if moved, err := s.MoveLead(ctx, first.ID, a); moved || err != nil || state() != [3]string{a, a, ""} {
		t.Fatalf("MoveLead to the take that leads: %v, %v, %v", moved, err, state())
	}
	if moved, err := s.MoveLead(ctx, first.ID, b); !moved || err != nil || state() != [3]string{b, b, ""} {
		t.Fatalf("MoveLead: %v, %v, %v, want the second take", moved, err, state())
	}
	// Not for a recording that picked nothing, nor with a take of another recording.
	if moved, err := s.MoveLead(ctx, second.ID, d); moved || err != nil || state() != [3]string{b, b, ""} {
		t.Fatalf("MoveLead of a recording that led nothing: %v, %v, %v", moved, err, state())
	}
	if moved, err := s.MoveLead(ctx, first.ID, d); moved || err != nil || state() != [3]string{b, b, ""} {
		t.Fatalf("MoveLead to another recording's take: %v, %v, %v", moved, err, state())
	}

	// A later recording that takes the lead takes it from the one before.
	check(t, s.LeadTake(ctx, second.ID, d))
	if got := state(); got != [3]string{d, "", d} {
		t.Fatalf("LeadTake of the second recording: %v", got)
	}
	if moved, err := s.MoveLead(ctx, first.ID, c); moved || err != nil || state() != [3]string{d, "", d} {
		t.Fatalf("MoveLead of the recording that leads no more: %v, %v, %v", moved, err, state())
	}

	for name, err := range map[string]error{
		"another recording's take": s.LeadTake(ctx, first.ID, d),
		"another song's take":      s.LeadTake(ctx, first.ID, foreign.Takes[0].ID),
		"an unknown take":          s.LeadTake(ctx, first.ID, "nope"),
		"an unknown recording":     s.LeadTake(ctx, "nope", a),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("LeadTake with %s: %v, want ErrNotFound", name, err)
		}
	}
	if got := state(); got != [3]string{d, "", d} {
		t.Fatalf("after refused calls: %v, want nothing changed", got)
	}
}

func TestUseTake_EndsTheQueuesLead(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))
	first := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{1, 2}))
	second := must[Recording](t)(s.AddRecording(ctx, song.ID, "l", "s", []int64{3, 4}))
	foreign := must[Recording](t)(s.AddRecording(ctx, other.ID, "l", "s", []int64{5, 6}))
	led := func(id string) string {
		t.Helper()
		return must[Recording](t)(s.Recording(ctx, id)).Led
	}
	current := func() string {
		t.Helper()
		return must[Song](t)(s.Song(ctx, song.ID)).TakeID
	}
	check(t, s.LeadTake(ctx, foreign.ID, foreign.Takes[0].ID))

	// The user takes over the very take the queue picked: it is theirs now, and the ranking leaves it.
	check(t, s.LeadTake(ctx, first.ID, first.Takes[0].ID))
	check(t, s.UseTake(ctx, song.ID, first.Takes[0].ID))
	if led(first.ID) != "" || current() != first.Takes[0].ID {
		t.Fatalf("after UseTake of the picked take: led %q, current %q", led(first.ID), current())
	}
	if moved, err := s.MoveLead(ctx, first.ID, first.Takes[1].ID); moved || err != nil || current() != first.Takes[0].ID {
		t.Fatalf("MoveLead after the user chose: %v, %v, current %q", moved, err, current())
	}

	// The user takes a take of another recording than the one that leads: that one leads no more either.
	check(t, s.LeadTake(ctx, first.ID, first.Takes[0].ID))
	check(t, s.UseTake(ctx, song.ID, second.Takes[1].ID))
	if led(first.ID) != "" || led(second.ID) != "" || current() != second.Takes[1].ID {
		t.Fatalf("after UseTake of another recording's take: led %q and %q, current %q", led(first.ID), led(second.ID), current())
	}
	if moved, err := s.MoveLead(ctx, first.ID, first.Takes[1].ID); moved || err != nil || current() != second.Takes[1].ID {
		t.Fatalf("MoveLead after the user chose elsewhere: %v, %v, current %q", moved, err, current())
	}

	// A take that is not the song's changes nothing, and another song's lead is its own.
	check(t, s.LeadTake(ctx, first.ID, first.Takes[0].ID))
	if err := s.UseTake(ctx, song.ID, foreign.Takes[1].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UseTake with another song's take: %v, want ErrNotFound", err)
	}
	if led(first.ID) != first.Takes[0].ID || current() != first.Takes[0].ID {
		t.Fatalf("after a refused UseTake: led %q, current %q, want both kept", led(first.ID), current())
	}
	if led(foreign.ID) != foreign.Takes[0].ID {
		t.Fatalf("the other song's recording: led %q, want it untouched", led(foreign.ID))
	}
}
