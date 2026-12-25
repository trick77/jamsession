package chat

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

// recording is a recording of the song's versions with n takes, all still queued.
func (e *env) recording(s store.Song, n int) store.Recording {
	e.t.Helper()
	rec, err := e.st.AddRecording(e.t.Context(), s.ID, s.LyricsID, s.StyleID, make([]int64, n))
	if err != nil {
		e.t.Fatal(err)
	}
	return rec
}

// finish makes a take one that can be heard, of that length.
func (e *env) finish(take store.Take, seconds float64) {
	e.t.Helper()
	take.Status, take.Audio, take.Seconds = store.TakeDone, api.AudioName(take.ID), seconds
	if err := e.st.UpdateTake(e.t.Context(), take); err != nil {
		e.t.Fatal(err)
	}
}

// lastUser is the message a request answers as the model reads it, the song's state included.
func lastUser(e *env, request int) string {
	e.t.Helper()
	req := e.llm.requests()[request]
	return req.Messages[len(req.Messages)-1].Text
}

func TestRecordFrom_markedMoment(t *testing.T) {
	e := newEnv(t, script(does(call(toolRecordFrom, `{"take":2,"seconds":45}`)), says("Ich nehme ab 0:45 neu auf.")))
	s, _, _ := e.written()
	// Two recordings: "Aufnahme 2" is on both cards, the mark says which one is meant.
	older := e.recording(s, 2)
	e.finish(older.Takes[1], 200)
	rec := e.recording(s, 3)
	e.finish(rec.Takes[1], 185)
	newest := e.recording(s, 2)
	e.finish(newest.Takes[1], 170)
	if err := e.st.UseTake(t.Context(), s.ID, older.Takes[1].ID); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "Ab hier neu aufnehmen.", api.Mark{Kind: api.MarkMoment, Ref: rec.Takes[1].ID, Seconds: 45, Label: "Aufnahme 2, bei 0:45"})

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := lastUser(e, 0), "The person points at: second 45 (0:45) of recording 2, take 2, which is 3:05 long."; !strings.Contains(got, want) {
		t.Errorf("the model is not given the take and the second, want %q in:\n%s", want, got)
	}
	if got, want := e.rec.retaken(), []retaken{{s.ID, rec.Takes[1].ID, 45, 1}}; !slices.Equal(got, want) {
		t.Fatalf("retakes %+v, want %+v", got, want)
	}
	if n := len(e.rec.recordings()); n != 0 {
		t.Errorf("%d whole recordings started", n)
	}
	res := toolResults(e.llm.requests()[1])
	if len(res) != 1 {
		t.Fatalf("results %q", res)
	}
	for _, want := range []string{"Recording from 0:45 of take 2 of recording 2 started: one new take", "The beginning up to 0:45 is kept",
		"a few minutes", "does NOT replace anything: take 2 of recording 2 stays", `"Übernehmen"`} {
		if !strings.Contains(res[0], want) {
			t.Errorf("result %q lacks %q", res[0], want)
		}
	}
	if strings.Contains(res[0], "NOT from those that count") {
		t.Errorf("result warns of changed versions where none changed: %q", res[0])
	}
	// The recorder adds the card; the conversation only answers.
	if got, want := kinds(th), "user assistant"; got != want {
		t.Errorf("thread %q, want %q", got, want)
	}
}

func TestRecordFrom_withoutAMark(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolRecordFrom, `{"recording":1,"take":1,"seconds":92.5,"count":3}`)),
		says("Ich nehme die zweite Hälfte neu auf."),
		does(call(toolRecordFrom, `{"take":2,"seconds":30}`)),
		says("Ich nehme ab 0:30 neu auf."),
		does(call(toolRecordFrom, `{}`)),
		says("Ich nehme neu auf."),
	))
	s, lyrics, _ := e.written()
	rec := e.recording(s, 2)
	e.finish(rec.Takes[0], 185)
	newest := e.recording(s, 2)
	e.finish(newest.Takes[0], 170)
	e.finish(newest.Takes[1], 171)
	ctx := t.Context()
	// The take that counts was sung from a text that no longer counts.
	newer, err := e.st.AddLyrics(ctx, s.ID, lyrics.Body+"\nneu", "de")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(e.st.UseTake(ctx, s.ID, rec.Takes[0].ID), e.st.UseLyrics(ctx, s.ID, newer.ID)); err != nil {
		t.Fatal(err)
	}

	// With its recording, a number is that recording's take. A retake is one take, whatever number of variants
	// the model asks for.
	e.say(s.ID, "die zweite Hälfte nochmal")
	e.answered(s.ID, store.ItemAssistant, 1)
	if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "Recording from 1:32 of take 1 of recording 1 started: one new take") ||
		!strings.Contains(res[0], "the text and style take 1 of recording 1 was made from, NOT from those that count now") {
		t.Errorf("result %q", res)
	}
	// A number alone is the newest take of that number that can be heard.
	e.say(s.ID, "Aufnahme 2 ab 0:30 neu, nur eine")
	e.answered(s.ID, store.ItemAssistant, 2)
	if res := toolResults(e.llm.requests()[3]); len(res) != 1 || !strings.Contains(res[0], "Recording from 0:30 of take 2 of recording 2 started") {
		t.Errorf("result %q", res)
	}
	// And a call that names nothing, with nothing marked, is the take that counts; without a point it is refused
	// in words the model can act on.
	e.say(s.ID, "nochmal")
	e.answered(s.ID, store.ItemAssistant, 3)
	if res := toolResults(e.llm.requests()[5]); len(res) != 1 ||
		!strings.HasPrefix(res[0], "NOT DONE: seconds must be a point inside the take, after its start and before its end. Take 1 of recording 1 is 3:05 long") {
		t.Errorf("result of a call without a point %q", res)
	}

	want := []retaken{{s.ID, rec.Takes[0].ID, 92.5, 1}, {s.ID, newest.Takes[1].ID, 30, 1}}
	if got := e.rec.retaken(); !slices.Equal(got, want) {
		t.Errorf("retakes %+v, want %+v", got, want)
	}
}

// TestRecordFrom_sameNumberOnTwoRecordings: "Aufnahme 1" is on every card. Said without more it is the card the
// person last got, not the take that counts; the recording's number picks the older one.
func TestRecordFrom_sameNumberOnTwoRecordings(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolRecordFrom, `{"take":1,"seconds":30}`)),
		says("Ich nehme ab 0:30 neu auf."),
		does(call(toolRecordFrom, `{"recording":1,"take":1,"seconds":40}`)),
		says("Ich nehme ab 0:40 neu auf."),
		does(call(toolRecordFrom, `{"recording":1,"seconds":50}`)),
		says("Ich nehme ab 0:50 neu auf."),
		does(call(toolRecordFrom, `{"recording":2,"take":3,"seconds":60}`)),
		says("Ich nehme ab 1:00 neu auf."),
	))
	s, _, _ := e.written()
	old := e.recording(s, 1)
	e.finish(old.Takes[0], 185)
	newest := e.recording(s, 3)
	e.finish(newest.Takes[0], 170)
	e.finish(newest.Takes[1], 171)
	e.finish(newest.Takes[2], 172)
	if err := e.st.UseTake(t.Context(), s.ID, old.Takes[0].ID); err != nil {
		t.Fatal(err)
	}

	e.say(s.ID, "Aufnahme 1 ab 0:30 neu")
	e.answered(s.ID, store.ItemAssistant, 1)
	// The model can tell the two takes 1 apart: every line names the recording.
	got := lastUser(e, 0)
	for _, want := range []string{
		"Take that counts: recording 1, take 1, 3:05 long\n",
		"Recording 2's other takes (the latest recording): take 1 (2:50); take 2 (2:51); take 3 (2:52)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the model is not told %q:\n%s", want, got)
		}
	}
	if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "Recording from 0:30 of take 1 of recording 2 started") ||
		!strings.Contains(res[0], "take 1 of recording 2 stays") {
		t.Errorf("result %q", res)
	}
	e.say(s.ID, "nein, die erste von vorhin, ab 0:40")
	e.answered(s.ID, store.ItemAssistant, 2)
	if res := toolResults(e.llm.requests()[3]); len(res) != 1 || !strings.Contains(res[0], "Recording from 0:40 of take 1 of recording 1 started") {
		t.Errorf("result %q", res)
	}
	// A recording without a take is the take that counts when it is that recording's.
	e.say(s.ID, "die, die jetzt gilt, ab 0:50")
	e.answered(s.ID, store.ItemAssistant, 3)
	// A mark does not win over a recording the model names.
	e.say(s.ID, "Aufnahme 3 der neuen ab 1:00", api.Mark{Kind: api.MarkMoment, Ref: old.Takes[0].ID, Seconds: 12})
	e.answered(s.ID, store.ItemAssistant, 4)

	want := []retaken{
		{s.ID, newest.Takes[0].ID, 30, 1}, {s.ID, old.Takes[0].ID, 40, 1},
		{s.ID, old.Takes[0].ID, 50, 1}, {s.ID, newest.Takes[2].ID, 60, 1},
	}
	if got := e.rec.retaken(); !slices.Equal(got, want) {
		t.Errorf("retakes %+v, want %+v", got, want)
	}
}

// TestRecordFrom_markWinsOverTheNumber: with a moment marked and no recording named, the marked take is meant,
// whatever number the model read off.
func TestRecordFrom_markWinsOverTheNumber(t *testing.T) {
	e := newEnv(t, script(does(call(toolRecordFrom, `{"take":1}`)), says("Ich nehme ab hier neu auf.")))
	s, _, _ := e.written()
	old := e.recording(s, 2)
	e.finish(old.Takes[0], 180)
	e.finish(old.Takes[1], 185)
	newest := e.recording(s, 1)
	e.finish(newest.Takes[0], 170)
	e.say(s.ID, "Ab hier neu aufnehmen.", api.Mark{Kind: api.MarkMoment, Ref: old.Takes[1].ID, Seconds: 61})
	e.answered(s.ID, store.ItemAssistant, 1)
	if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "Recording from 1:01 of take 2 of recording 1 started") {
		t.Errorf("result %q", res)
	}
	if got, want := e.rec.retaken(), []retaken{{s.ID, old.Takes[1].ID, 61, 1}}; !slices.Equal(got, want) {
		t.Errorf("retakes %+v, want %+v", got, want)
	}
}

func TestRecordFrom_markGivesThePoint(t *testing.T) {
	// The model passes no arguments at all: the marked moment carries both.
	e := newEnv(t, script(does(call(toolRecordFrom, `{}`)), says("Ich nehme ab hier neu auf.")))
	s, _, _ := e.written()
	rec := e.recording(s, 1)
	e.finish(rec.Takes[0], 185)
	e.say(s.ID, "Ab hier neu aufnehmen.", api.Mark{Kind: api.MarkMoment, Ref: rec.Takes[0].ID, Seconds: 61, Label: "Aufnahme 1, bei 1:01"})
	e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := e.rec.retaken(), []retaken{{s.ID, rec.Takes[0].ID, 61, 1}}; !slices.Equal(got, want) {
		t.Errorf("retakes %+v, want %+v", got, want)
	}
}

func TestRecordFrom_refused(t *testing.T) {
	e := newEnv(t, script(
		does(
			call(toolRecordFrom, `{"take":5,"seconds":30}`),
			call(toolRecordFrom, `{"take":2,"seconds":30}`),
			call(toolRecordFrom, `{"take":3,"seconds":30}`),
			call(toolRecordFrom, `{"take":1,"seconds":0}`),
			call(toolRecordFrom, `{"take":1,"seconds":185}`),
			call(toolRecordFrom, `{"take":1,"seconds":-4}`),
			call(toolRecordFrom, `{"take":"eins"}`),
			call(toolRecordFrom, `{"recording":4,"take":1,"seconds":30}`),
			call(toolRecordFrom, `{"recording":1,"take":7,"seconds":30}`),
			call(toolRecordFrom, `{"recording":1,"seconds":30}`),
			call(toolRecordFrom, `{"seconds":30}`),
			call(toolRecordFrom, `{"take":1,"seconds":30}`),
			call(toolRecordFrom, `{"take":1,"seconds":60}`),
			call(toolRecord, `{}`),
		),
		says("Ich nehme ab 0:30 neu auf."),
	))
	s, _, _ := e.written()
	rec := e.recording(s, 3)
	e.finish(rec.Takes[0], 185)
	running := rec.Takes[1]
	running.Status = store.TakeRunning
	failed := rec.Takes[2]
	failed.Status = store.TakeFailed
	if err := errors.Join(e.st.UpdateTake(t.Context(), running), e.st.UpdateTake(t.Context(), failed)); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "ab 0:30 neu")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	res := toolResults(e.llm.requests()[1])
	if len(res) != 14 {
		t.Fatalf("function results %d, want 14: %q", len(res), res)
	}
	for i, want := range []string{
		"NOT DONE: there is no take 5; the newest finished ones are in recording 1: take 1 (3:05 long)",
		"NOT DONE: take 2 of recording 1 is still being recorded",
		"NOT DONE: take 3 of recording 1 was never finished, there is nothing of it to keep; the newest finished ones are in recording 1: take 1 (3:05 long)",
		"NOT DONE: seconds must be a point inside the take, after its start and before its end. Take 1 of recording 1 is 3:05 long (185 seconds).",
		"NOT DONE: seconds must be a point inside the take",
		"NOT DONE: seconds must be a point inside the take",
		"NOT DONE: the arguments of record_from",
		"NOT DONE: there is no recording 4; the newest finished ones are in recording 1: take 1 (3:05 long)",
		"NOT DONE: recording 1 has no take 7, it has 3",
		"NOT DONE: no take given. Recording 1 has 3 takes",
		"NOT DONE: no take given. Pass the recording and the number of the take",
		"Recording from 0:30 of take 1 of recording 1 started",
		"already started in this turn",
		"already started in this turn",
	} {
		if !strings.Contains(res[i], want) {
			t.Errorf("result %d = %q, want it to contain %q", i, res[i], want)
		}
	}
	// One recording per turn, whichever function asks for it.
	if got, want := e.rec.retaken(), []retaken{{s.ID, rec.Takes[0].ID, 30, 1}}; !slices.Equal(got, want) {
		t.Errorf("retakes %+v, want %+v", got, want)
	}
	if n := len(e.rec.recordings()); n != 0 {
		t.Errorf("%d whole recordings beside the one from a point", n)
	}
}

func TestRecordFrom_afterARecordingInTheSameTurn(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolRecord, `{}`), call(toolRecordFrom, `{"take":1,"seconds":30}`)),
		says("Ich nehme auf."),
	))
	s, _, _ := e.written()
	rec := e.recording(s, 1)
	e.finish(rec.Takes[0], 185)
	e.say(s.ID, "nimm auf, und ab 0:30 neu")
	e.answered(s.ID, store.ItemAssistant, 1)
	if res := toolResults(e.llm.requests()[1]); len(res) != 2 || !strings.Contains(res[1], "already started in this turn") {
		t.Errorf("results %q", res)
	}
	if len(e.rec.recordings()) != 1 || len(e.rec.retaken()) != 0 {
		t.Errorf("recordings %+v, retakes %+v", e.rec.recordings(), e.rec.retaken())
	}
}

func TestRecordFrom_musicModel(t *testing.T) {
	for model, retakes := range map[string]int{"": 1, "acestep-v15-Flash": 1, "flash": 1, "acestep-v15-turbo": 0} {
		t.Run("model "+model, func(t *testing.T) {
			e := newEnv(t, script(does(call(toolRecordFrom, `{"take":1,"seconds":30}`)), says("Gesagt.")))
			e.rec.model = model
			s, _, _ := e.written()
			rec := e.recording(s, 1)
			e.finish(rec.Takes[0], 185)
			e.say(s.ID, "ab 0:30 neu")
			e.answered(s.ID, store.ItemAssistant, 1)
			if got := len(e.rec.retaken()); got != retakes {
				t.Errorf("%d retakes, want %d", got, retakes)
			}
			res := toolResults(e.llm.requests()[1])
			if len(res) != 1 {
				t.Fatalf("results %q", res)
			}
			// Refused in words the model can act on: what cannot be done, and what can instead.
			refused := strings.HasPrefix(res[0], "NOT DONE: the music model in use cannot record from a point on") &&
				strings.Contains(res[0], "record the whole song again (record)")
			if refused != (retakes == 0) {
				t.Errorf("result %q", res[0])
			}
		})
	}
}

// TestRecordFrom_recorderRefuses: what the queue refuses of its own view of the take is said to the model, which
// answers the person; the turn does not fail and nothing counts as recorded.
func TestRecordFrom_recorderRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want []string
	}{
		"no retake": {api.ErrNoRetake, []string{"NOT DONE: the music model in use cannot record from a point on", "record the whole song again (record)"}},
		"outside": {fmt.Errorf("render: %w", api.ErrOutside), []string{"NOT DONE: seconds must be a point inside the take, after its start " +
			"and before its end. Take 1 of recording 1 is 3:05 long (185 seconds)."}},
		"no take": {api.ErrNoTake, []string{"NOT DONE: take 1 of recording 1 cannot be recorded on from, there is nothing of it to keep",
			"record the whole song again (record)"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, script(
				does(call(toolRecordFrom, `{"take":1,"seconds":30}`), call(toolRecordFrom, `{"take":1,"seconds":31}`)),
				says("Das geht gerade nicht."),
			))
			e.rec.err = tc.err
			s, _, _ := e.written()
			rec := e.recording(s, 1)
			e.finish(rec.Takes[0], 185)
			e.say(s.ID, "ab 0:30 neu")
			th := e.answered(s.ID, store.ItemAssistant, 1)
			if got, want := kinds(th), "user assistant"; got != want {
				t.Errorf("thread %q, want %q", got, want)
			}
			res := toolResults(e.llm.requests()[1])
			// The second call is refused the same way: a refused one is not "a recording already started".
			if len(res) != 2 {
				t.Fatalf("results %q", res)
			}
			for _, r := range res {
				for _, want := range tc.want {
					if !strings.Contains(r, want) {
						t.Errorf("result %q lacks %q", r, want)
					}
				}
			}
		})
	}
}

func TestRecordFrom_recorderFails(t *testing.T) {
	// Anything else the queue answers fails the turn.
	e := newEnv(t, script(does(call(toolRecordFrom, `{"take":1,"seconds":30}`))))
	e.rec.err = errors.New("render: the worker is on fire")
	s, _, _ := e.written()
	rec := e.recording(s, 1)
	e.finish(rec.Takes[0], 185)
	e.say(s.ID, "ab 0:30 neu")
	th := e.answered(s.ID, store.ItemNote, 1)
	if note := th.Items[len(th.Items)-1]; note.Text != sayFailed {
		t.Errorf("note %q, want %q", note.Text, sayFailed)
	}
}

// heardLines is a text of eight lines in four sections, of which a take sings six.
func heardLines() []store.Line {
	return []store.Line{
		{Index: 1, Text: "Der Bus fährt ohne mich", Section: "Verse 1", State: store.LineUnsung},
		{Index: 2, Text: "Ich steh im Regen da", Section: "Verse 1", State: store.LineSure, Start: 12.4, End: 16},
		{Index: 5, Text: "Komm heim, komm heim", Section: "Chorus", State: store.LineSure, Start: 41, End: 45},
		{Index: 6, Text: "(komm heim)", Section: "Chorus", Backing: true, State: store.LineUnsure, Start: 45, End: 47},
		{Index: 9, Text: "Die Tür steht offen", Section: "Verse 2", State: store.LineUnsung},
		{Index: 10, Text: "Niemand fragt, wo ich war", Section: "Verse 2", State: store.LineUnsung},
		{Index: 13, Text: "Komm heim, komm heim", Section: "Chorus", State: store.LineSure, Start: 101, End: 105},
		{Index: 14, Text: "(komm heim)", Section: "Chorus", Backing: true, State: store.LineSure, Start: 105.9, End: 107},
	}
}

func TestStand_whatTheAppHeard(t *testing.T) {
	lines := heardLines()
	song := store.Song{ID: "s", LyricsID: "l1", StyleID: "st1", TakeID: "t2"}
	th := store.Thread{
		Song:   song,
		Lyrics: []store.Lyrics{{ID: "l1", Body: "[Verse 1]\na"}},
		Styles: []store.Style{{ID: "st1"}},
		Recordings: []store.Recording{
			{ID: "r1", LyricsID: "l1", StyleID: "st1", Status: store.RecordingDone, Takes: []store.Take{
				{ID: "t1", Status: store.TakeFailed, Fidelity: -1},
				{ID: "t2", Status: store.TakeDone, HasAudio: true, Seconds: 185.7, Fidelity: 0.625, Lines: lines},
			}},
			{ID: "r2", LyricsID: "l1", StyleID: "st1", Status: store.RecordingRunning, Takes: []store.Take{
				{ID: "t3", Status: store.TakeDone, HasAudio: true, Seconds: 170, Fidelity: 1,
					Lines: []store.Line{{Text: "a", State: store.LineSure}, {Text: "b", State: store.LineUnsure}}},
				{ID: "t4", Status: store.TakeDone, HasAudio: true, Seconds: 171, Fidelity: 0.5,
					Lines: []store.Line{{Text: "a", State: store.LineSure}, {Text: "b", State: store.LineUnsung}}},
				{ID: "t5", Status: store.TakeDone, HasAudio: true, Seconds: 172, Fidelity: -1},
				{ID: "t6", Status: store.TakeRunning, Fidelity: -1},
			}},
		},
	}
	got := stand(th, around{})
	for _, want := range []string{
		`Take that counts: recording 1, take 2, 3:05 long. The app heard: sings 5 of 8 lines; not sung: "Der Bus fährt ohne mich" (Verse 1), ` +
			`"Die Tür steht offen" (Verse 2), "Niemand fragt, wo ich war" (Verse 2)` + "\n",
		// Verse 2 is not sung at all, so it has no time; the chorus comes twice.
		"Its sections start at: Verse 1 0:12, Chorus 0:41, Chorus 1:41\n",
		"Recording 2's other takes (the latest recording): take 1 (2:50) sings 2 of 2 lines; take 2 (2:51) sings 1 of 2 lines; take 3 (2:52)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stand lacks %q:\n%s", want, got)
		}
	}

	// More left out than is listed: the rest is counted, not quoted.
	for i := range lines {
		lines[i].State = store.LineUnsung
	}
	th.Recordings[0].Takes[1].Fidelity = 0
	got = stand(th, around{})
	if want := `sings 0 of 8 lines; not sung: "Der Bus fährt ohne mich" (Verse 1), "Ich steh im Regen da" (Verse 1), ` +
		`"Komm heim, komm heim" (Chorus) and 5 more` + "\n"; !strings.Contains(got, want) {
		t.Errorf("stand lacks %q:\n%s", want, got)
	}
	if strings.Contains(got, "sections start") {
		t.Errorf("section times for a take that sings nothing:\n%s", got)
	}

	// Nobody listened yet: the take's number and length, and not a word about what it sings.
	th.Recordings[0].Takes[1].Fidelity, th.Recordings[0].Takes[1].Lines = -1, nil
	th.Recordings = th.Recordings[:1]
	got = stand(th, around{})
	if !strings.Contains(got, "Take that counts: recording 1, take 2, 3:05 long\n") {
		t.Errorf("stand lacks the take that counts:\n%s", got)
	}
	for _, not := range []string{"sings", "heard", "sections start", "Recording 1's"} {
		if strings.Contains(got, not) {
			t.Errorf("stand says %q of a take nobody listened to:\n%s", not, got)
		}
	}

	// No take counts: the newest recording's takes are all there is to name.
	th.Song.TakeID = ""
	if got = stand(th, around{}); !strings.Contains(got, "Recording 1's takes (the latest recording): take 2 (3:05)\n") || strings.Contains(got, "Take that counts") {
		t.Errorf("stand:\n%s", got)
	}
}

func TestSectionStarts_capped(t *testing.T) {
	var lines []store.Line
	for i := range sectionsShown + 3 {
		lines = append(lines, store.Line{Text: "la", Section: strings.Repeat("x", i+1), State: store.LineSure, Start: float64(i * 10)})
	}
	got := sectionStarts(lines)
	if n := strings.Count(got, ", "); n != sectionsShown || !strings.HasSuffix(got, ", and 3 more") {
		t.Errorf("section starts %q, want %d and the rest counted", got, sectionsShown)
	}
}

// TestStand_heardFromTheStore reads the lines back through the store: the model is told what was stored.
func TestStand_heardFromTheStore(t *testing.T) {
	e := newEnv(t, script(says("Im ersten Teil fehlt eine Zeile.")))
	s, _, _ := e.written()
	rec := e.recording(s, 1)
	e.finish(rec.Takes[0], 185)
	ctx := t.Context()
	if err := errors.Join(e.st.SetLines(ctx, rec.Takes[0].ID, heardLines(), 0.625, 0), e.st.UseTake(ctx, s.ID, rec.Takes[0].ID)); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "Fehlt etwas im Song?")
	e.answered(s.ID, store.ItemAssistant, 1)
	got := lastUser(e, 0)
	for _, want := range []string{
		"Take that counts: recording 1, take 1, 3:05 long. The app heard: sings 5 of 8 lines; not sung: ",
		"Its sections start at: Verse 1 0:12, Chorus 0:41, Chorus 1:41\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the model is not told %q:\n%s", want, got)
		}
	}
}
