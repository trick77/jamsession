package render

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// newLinesRig is a rig whose worker can listen for lines, with its queue running.
func newLinesRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.w.info.Lines = true
	r.run(r.q)
	return r
}

// entered waits for the next listening to reach the worker and returns the worker's id of its take.
func (r *rig) entered() string {
	r.t.Helper()
	return waittest.Recv(r.t, "a listening reaching the worker", r.w.linesEntered)
}

// answer lets the listening in flight end with that.
func (r *rig) answer(al workerapi.Alignment, err error) {
	r.w.linesReplies <- linesReply{al, err}
}

// byRef is the take of the recording that the worker knows under that id.
func (r *rig) byRef(rec store.Recording, ref string) store.Take {
	r.t.Helper()
	for _, t := range r.recording(rec.ID).Takes {
		if t.WorkerRef == ref {
			return t
		}
	}
	r.t.Fatalf("no take %s in recording %s", ref, rec.ID)
	return store.Take{}
}

func (r *rig) waitAlign(takeID, state string) store.Take {
	r.t.Helper()
	waittest.For(r.t, "listening "+state, func() bool {
		t, err := r.st.Take(r.t.Context(), takeID)
		return err == nil && t.Align == state
	})
	return r.take(takeID)
}

// announced closes once a notification for the rig's song finds cond true: what cond sees was told to the page.
func (r *rig) announced(cond func() bool) <-chan struct{} {
	ch := make(chan struct{})
	var once sync.Once
	r.n.mu.Lock()
	r.n.hook = func(songID string) {
		if songID == r.song.ID && cond() {
			once.Do(func() { close(ch) })
		}
	}
	r.n.mu.Unlock()
	return ch
}

func TestSung(t *testing.T) {
	for lyrics, want := range map[string]bool{
		"":                               false,
		"\n \n":                          false,
		"[Intro]\n\n[Instrumental]\n":    false,
		"  [Guitar Solo]  ":              false,
		"[verse]\nDer Zug rollt an":      true,
		"(ooh)":                          true,
		"[halb offen\nund zu]":           true,
		"[Chorus]\r\nNachtzug nach Chur": true,
	} {
		if got := sung(lyrics); got != want {
			t.Errorf("sung(%q) = %v, want %v", lyrics, got, want)
		}
	}
}

func TestLines_StoredAndAnnounced(t *testing.T) {
	r := newLinesRig(t)
	var takeID string
	var mu sync.Mutex
	told := r.announced(func() bool {
		mu.Lock()
		id := takeID
		mu.Unlock()
		if id == "" {
			return false
		}
		t, err := r.st.Take(context.Background(), id)
		return err == nil && t.Align == store.AlignDone && t.Reason != ""
	})
	rec := r.done(1)
	mu.Lock()
	takeID = rec.Takes[0].ID
	mu.Unlock()

	if ref := r.entered(); ref != "w1" {
		t.Fatalf("listening to %q, want w1", ref)
	}
	want := linesCall{ref: "w1", req: workerapi.AlignRequest{Lyrics: "[verse]\nDer Zug rollt an", Language: "de"}}
	if got := r.w.listened(); len(got) != 1 || got[0] != want {
		t.Fatalf("asked the worker %+v, want %+v", got, want)
	}
	if got := r.take(takeID); got.Align != store.AlignRunning || len(got.Lines) != 0 || got.Fidelity != -1 {
		t.Fatalf("take while it is listened to: %+v", got)
	}

	r.answer(workerapi.Alignment{Fidelity: 1, Extra: 0.25, Lines: []workerapi.Line{
		{Index: 1, Text: "Der Zug rollt an", Section: "verse", State: workerapi.LineSure, Start: 12.5, End: 15},
		{Index: 2, Text: "(rollt an)", Section: "verse", Backing: true, State: workerapi.LineUnsung},
	}}, nil)
	waittest.Done(t, "the lines told to the page", told)
	got := r.take(takeID)
	wantLines := []store.Line{
		{Index: 1, Text: "Der Zug rollt an", Section: "verse", State: store.LineSure, Start: 12.5, End: 15},
		{Index: 2, Text: "(rollt an)", Section: "verse", Backing: true, State: store.LineUnsung},
	}
	if got.Align != store.AlignDone || got.Fidelity != 1 || got.Extra != 0.25 || !slices.Equal(got.Lines, wantLines) {
		t.Fatalf("take after the listening: %+v", got)
	}
	if got.Reason != reasonWhole {
		t.Fatalf("reason %q, want %q", got.Reason, reasonWhole)
	}
	// What the recording loop stored about the take is still there.
	if got.Status != store.TakeDone || !got.HasAudio {
		t.Fatalf("take %+v lost its recording", got)
	}
}

func TestLines_InstrumentalNeverQueued(t *testing.T) {
	r := newLinesRig(t)
	ctx := t.Context()
	headings, err := r.st.AddLyrics(ctx, r.song.ID, "[Intro]\n\n[Instrumental]\n", "de")
	if err != nil {
		t.Fatal(err)
	}
	for i, lyricsID := range []string{"", headings.ID} {
		id, err := r.q.Record(ctx, r.song.ID, lyricsID, r.style.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		ref := r.waitSent(id)[0]
		r.w.finish(ref, "audio")
		if take := r.waitStatus(id, store.RecordingDone).Takes[0]; take.Align != store.AlignNone {
			t.Fatalf("recording %d without a sung line: listening %q", i, take.Align)
		}
	}
	// A song with words right behind them is listened to, and is the only one the worker ever hears of.
	sungRec := r.done(1)
	if ref := r.entered(); ref != "w3" {
		t.Fatalf("listening to %q, want only w3", ref)
	}
	r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	r.waitAlign(sungRec.Takes[0].ID, store.AlignDone)
	if got := r.w.listened(); len(got) != 1 {
		t.Fatalf("listenings %+v, want one", got)
	}
}

func TestLines_NoAligner_NotQueued(t *testing.T) {
	r := newRig(t)
	r.run(r.q)
	rec := r.done(2)
	for _, take := range rec.Takes {
		if take.Align != store.AlignNone || take.Reason != "" {
			t.Fatalf("take %+v, want nothing pending without an aligner", take)
		}
	}
	// The worker was asked for its model once, and whether it can listen once per take, and said no.
	if n := r.w.infoCount(); n != 3 {
		t.Fatalf("info calls %d, want 3", n)
	}
	// One that appears later is used from then on.
	r.w.setInfo(func(i *workerapi.Info) { i.Lines = true })
	later := r.done(1)
	if ref := r.entered(); ref != "w3" {
		t.Fatalf("listening to %q, want w3", ref)
	}
	r.answer(workerapi.Alignment{Fidelity: 0.5}, nil)
	r.waitAlign(later.Takes[0].ID, store.AlignDone)
	if got := r.w.listened(); len(got) != 1 {
		t.Fatalf("listenings %+v, want one", got)
	}
}

func TestLines_WorkerAway_RequeuedUntilItAnswers(t *testing.T) {
	r := newLinesRig(t)
	take := r.done(1).Takes[0]
	// Only a take that waits again is claimed again: each new call proves the one before went back to the queue.
	for _, err := range []error{
		errors.New("dial tcp: connect: no route to host"),
		&StatusError{Code: 503, Message: "the aligner is busy"},
		errors.New("read: connection reset by peer"),
	} {
		r.entered()
		r.answer(workerapi.Alignment{}, err)
	}
	r.entered()
	r.answer(workerapi.Alignment{Fidelity: 0.75, Extra: 0.1}, nil)
	got := r.waitAlign(take.ID, store.AlignDone)
	if got.Fidelity != 0.75 || got.Extra != 0.1 {
		t.Fatalf("take %+v", got)
	}
	if n := len(r.w.listened()); n != 4 {
		t.Fatalf("listenings %d, want 3 lost and 1 answered", n)
	}
}

func TestLines_WorkerCannot_FailedAndOn(t *testing.T) {
	for name, failure := range map[string]error{
		"no aligner":      &StatusError{Code: 501, Message: "no aligner installed"},
		"bad request":     &StatusError{Code: 400, Message: "lyrics are required"},
		"take unknown":    &StatusError{Code: 404, Message: "no such take"},
		"aligner broke":   &StatusError{Code: 502, Message: "aligner exited 1"},
		"unreadable body": &answerError{errors.New("worker: POST /v1/takes/w1/lines: invalid character '<'")},
	} {
		t.Run(name, func(t *testing.T) {
			r := newLinesRig(t)
			rec := r.done(2)
			first := r.byRef(rec, r.entered())
			r.answer(workerapi.Alignment{}, failure)
			// The next take reaching the worker proves the first one was dealt with.
			second := r.byRef(rec, r.entered())
			if got := r.take(first.ID); got.Align != store.AlignFailed || got.Fidelity != -1 {
				t.Fatalf("take after %v: %+v, want its listening failed", failure, got)
			}
			if second.ID == first.ID {
				t.Fatal("the failed take was listened to again")
			}
			r.answer(workerapi.Alignment{Fidelity: 0.9}, nil)
			r.waitAlign(second.ID, store.AlignDone)
			if n := len(r.w.listened()); n != 2 {
				t.Fatalf("listenings %d, want one per take", n)
			}
		})
	}
}

func TestLines_OutOfTime_AskedAgainThenGivenUp(t *testing.T) {
	r := newRig(t)
	r.w.info.Lines = true
	r.o.LinesTimeout, r.o.MaxTries = time.Millisecond, 2
	r.q = r.queue()
	r.run(r.q)
	take := r.done(1).Takes[0]
	// Nobody answers: the fake waits until the caller gives up.
	r.entered()
	r.entered()
	r.waitAlign(take.ID, store.AlignFailed)
	if n := len(r.w.listened()); n != 2 {
		t.Fatalf("listenings %d, want 2 before it is given up", n)
	}
}

func TestLines_OneAtATime(t *testing.T) {
	r := newLinesRig(t)
	rec := r.done(3)
	first := r.byRef(rec, r.entered())
	// The others wait with their audio: nothing but the listening in flight keeps the loop from them.
	for _, take := range rec.Takes {
		if take.ID != first.ID {
			r.waitAlign(take.ID, store.AlignQueued)
		}
	}
	if n := len(r.w.listened()); n != 1 {
		t.Fatalf("listenings %d while the first is in flight, want 1", n)
	}
	r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	for range 2 {
		r.entered()
		r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	}
	for _, take := range rec.Takes {
		r.waitAlign(take.ID, store.AlignDone)
	}
	r.w.mu.Lock()
	most := r.w.mostListening
	r.w.mu.Unlock()
	if most != 1 {
		t.Fatalf("%d listenings at once, want 1", most)
	}
	// Oldest first.
	var order []string
	for _, c := range r.w.listened() {
		order = append(order, c.ref)
	}
	if want := []string{"w1", "w2", "w3"}; !slices.Equal(order, want) {
		t.Fatalf("listened in order %v, want %v", order, want)
	}
}

func TestLines_ShutdownAndRestart(t *testing.T) {
	r := newRig(t)
	r.w.info.Lines = true
	stop := r.run(r.q)
	take := r.done(1).Takes[0]
	r.entered()

	// Stopped in the middle of the listening: the take waits again.
	stop()
	if got := r.take(take.ID); got.Align != store.AlignQueued {
		t.Fatalf("listening %q after the shutdown, want queued", got.Align)
	}
	// A crash leaves it marked running instead.
	if _, ok, err := r.st.ClaimAlign(t.Context()); err != nil || !ok {
		t.Fatalf("claim: %v, %v", ok, err)
	}

	r.q = r.queue()
	r.run(r.q)
	if ref := r.entered(); ref != "w1" {
		t.Fatalf("listening to %q after the restart, want w1", ref)
	}
	r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	if got := r.waitAlign(take.ID, store.AlignDone); got.Fidelity != 1 {
		t.Fatalf("take %+v", got)
	}
	if n := r.w.audioCount("w1"); n != 1 {
		t.Fatalf("downloads %d, want the audio fetched once", n)
	}
}

func TestLines_SongDeletedWhileListening(t *testing.T) {
	r := newLinesRig(t)
	r.done(1)
	r.entered()
	if err := r.st.DeleteSong(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	// A cancel of what is gone has nothing to stop either.
	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	r.answer(workerapi.Alignment{Fidelity: 1, Lines: []workerapi.Line{{Index: 1, Text: "Der Zug rollt an"}}}, nil)

	// The loop drops what is gone and listens to the next song's take.
	r.song, r.lyrics, r.style = r.newSong("Other")
	next := r.done(1)
	if ref := r.entered(); ref != "w2" {
		t.Fatalf("listening to %q, want w2", ref)
	}
	r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	r.waitAlign(next.Takes[0].ID, store.AlignDone)
	if songs, err := r.st.Songs(t.Context()); err != nil || len(songs) != 1 {
		t.Fatalf("songs %+v (%v), want only the second", songs, err)
	}
}

func TestLead(t *testing.T) {
	take := func(i int, fidelity, extra float64) store.Take {
		return store.Take{ID: fmt.Sprintf("t%d", i), Audio: "a.mp3", Fidelity: fidelity, Extra: extra}
	}
	silent := store.Take{ID: "t9", Fidelity: 1, Extra: 0}
	for name, tc := range map[string]struct {
		takes  []store.Take
		leader string
		reason string
	}{
		"whole text, less beside it": {[]store.Take{take(1, 0.8, 0), take(2, 1, 0.2), take(3, 1, 0.1)}, "t3", reasonWhole},
		"most of the text":           {[]store.Take{take(1, 0.5, 0), take(2, 0.9, 0.4)}, "t2", reasonMost},
		"equal: the earlier":         {[]store.Take{take(1, 0.9, 0.1), take(2, 0.9, 0.1)}, "t1", reasonMost},
		"rounded up to whole":        {[]store.Take{take(1, 0.995, 0)}, "t1", reasonWhole},
		"just short of whole":        {[]store.Take{take(1, 0.99, 0), take(2, 0.5, 0)}, "t1", reasonMost},
		"alone and not whole":        {[]store.Take{take(1, 0.99, 0)}, "", ""},
		"unknown beside known":       {[]store.Take{take(1, -1, -1), take(2, 0, 0)}, "t2", reasonMost},
		"all unknown":                {[]store.Take{take(1, -1, -1), take(2, -1, -1)}, "", ""},
		"no audio cannot lead":       {[]store.Take{silent, take(1, 0.3, 0), take(2, 0.2, 0)}, "t1", reasonMost},
		"nothing with audio":         {[]store.Take{silent}, "", ""},
	} {
		got := lead(tc.takes)
		for _, tk := range tc.takes {
			reason, ok := got[tk.ID]
			want := ""
			if tk.ID == tc.leader {
				want = tc.reason
			}
			if ok != (tk.Audio != "") || reason != want {
				t.Errorf("%s: take %s: reason %q (set %v), want %q", name, tk.ID, reason, ok, want)
			}
		}
	}
}

func TestReasons_OnlyOnceAllListeningsEnded(t *testing.T) {
	r := newLinesRig(t)
	rec := r.done(3)
	found := map[string]workerapi.Alignment{
		"w1": {Fidelity: 0.8, Extra: 0},
		"w2": {Fidelity: 1, Extra: 0.2},
		"w3": {Fidelity: 1, Extra: 0.1},
	}
	reasons := func() []string {
		var out []string
		for _, take := range r.recording(rec.ID).Takes {
			out = append(out, take.Reason)
		}
		return out
	}
	r.answer(found[r.entered()], nil)
	r.answer(found[r.entered()], nil)
	// The third take reached the worker: the two results before it are stored and were looked at.
	last := r.entered()
	if got := reasons(); !slices.Equal(got, []string{"", "", ""}) {
		t.Fatalf("reasons %q while a take is still listened to, want none", got)
	}
	r.answer(found[last], nil)
	waittest.For(t, "a take leading", func() bool { return slices.Contains(reasons(), reasonWhole) })
	if got, want := reasons(), []string{"", "", reasonWhole}; !slices.Equal(got, want) {
		t.Fatalf("reasons %q, want %q", got, want)
	}
	// Said once: asking again changes nothing.
	if changed, err := r.q.rank(t.Context(), rec.ID); err != nil || changed {
		t.Fatalf("rank again: %v, %v; want nothing written", changed, err)
	}
}

func TestReasons_NobodyListenedTo_None(t *testing.T) {
	r := newRig(t)
	r.w.info.Lines = true
	stop := r.run(r.q)
	rec := r.done(2)
	for range 2 {
		r.entered()
		r.answer(workerapi.Alignment{}, &StatusError{Code: 501})
	}
	for _, take := range rec.Takes {
		r.waitAlign(take.ID, store.AlignFailed)
	}
	// The loop ends only after it followed the last failure up.
	stop()
	for _, take := range r.recording(rec.ID).Takes {
		if take.Reason != "" {
			t.Fatalf("take %+v leads without anybody listened to", take)
		}
	}
	if reasons := lead(r.recording(rec.ID).Takes); len(reasons) != 2 {
		t.Fatalf("reasons %v, want an empty one for each take with audio", reasons)
	}
}

func TestReasons_SetWhenTheRecordingEnds(t *testing.T) {
	// No aligner now, but one take was listened to before: the end of the recording is what settles the order.
	r := newRig(t)
	r.run(r.q)
	id := r.record(2)
	r.waitSent(id)
	r.w.finish("w1", "one")
	var first store.Take
	waittest.For(t, "the first take fetched", func() bool {
		first = r.recording(id).Takes[0]
		return first.HasAudio
	})
	if err := r.st.SetLines(t.Context(), first.ID, nil, 0.9, 0.3); err != nil {
		t.Fatal(err)
	}
	// The second take is polled on, so the loop had its chance, and said nothing while that take is open.
	polled := r.w.pollCount("w2")
	waittest.For(t, "polls of the second", func() bool { return r.w.pollCount("w2") >= polled+3 })
	if got := r.take(first.ID); got.Reason != "" {
		t.Fatalf("reason %q while a take still records", got.Reason)
	}
	r.w.finish("w2", "two")
	rec := r.waitStatus(id, store.RecordingDone)
	if rec.Takes[0].Reason != reasonMost || rec.Takes[1].Reason != "" {
		t.Fatalf("reasons %q and %q, want the first to lead with %q", rec.Takes[0].Reason, rec.Takes[1].Reason, reasonMost)
	}
}

func TestReasons_SetWhenTheRecordingIsCancelled(t *testing.T) {
	r := newLinesRig(t)
	id := r.record(2)
	r.waitSent(id)
	r.w.finish("w1", "one")
	first := r.recording(id).Takes[0]
	r.waitAlign(first.ID, store.AlignQueued)
	// The second take never ends by itself; the cancel ends the waiting for it, and the Mac is free to listen.
	if err := r.q.Cancel(t.Context(), r.song.ID); err != nil {
		t.Fatal(err)
	}
	if ref := r.entered(); ref != "w1" {
		t.Fatalf("listening to %q after the cancel, want w1", ref)
	}
	r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	waittest.For(t, "the first take leading", func() bool { return r.take(first.ID).Reason == reasonWhole })
	// Nobody picked a take of a recording that was cancelled, so none is moved either.
	if got := r.currentTake(); got != "" {
		t.Fatalf("current take %q after the cancel, want none", got)
	}
}

func TestListenLanguage(t *testing.T) {
	for code, want := range map[string]string{
		"de":         "de",
		"DE":         "de",
		" en ":       "en",
		"deu":        "de",
		"GER":        "de",
		"eng":        "en",
		"fra":        "fr",
		"fre":        "fr",
		"ita":        "it",
		"spa":        "es",
		"por":        "pt",
		"nld":        "nl",
		"dut":        "nl",
		"pt-BR":      "pt-BR",
		"PT-br":      "pt-br",
		"por-BR":     "pt-BR",
		"de_CH":      "de-CH",
		"zh-Hant-TW": "zh-Hant-TW",
		"es-419":     "es-419",
		// Three letters the table does not know are a code all the same.
		"gsw": "gsw",
		// A region that is none goes, the language stays.
		"de-":      "de",
		"de-C H":   "de",
		"de--CH":   "de",
		"":         anyLanguage,
		"   ":      anyLanguage,
		"auto":     anyLanguage,
		"German":   anyLanguage,
		"d":        anyLanguage,
		"d3":       anyLanguage,
		"dé":       anyLanguage,
		"-CH":      anyLanguage,
		"unknown":  anyLanguage,
		"de, en":   anyLanguage,
		"deutsch ": anyLanguage,
	} {
		if got := listenLanguage(code); got != want {
			t.Errorf("listenLanguage(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestLines_LanguageNobodyCanName_Detected(t *testing.T) {
	r := newLinesRig(t)
	for i, tc := range []struct{ stored, sent string }{
		{"", anyLanguage},
		{"Schweizerdeutsch", anyLanguage},
		{"DEU", "de"},
		{"pt_BR", "pt-BR"},
	} {
		lyrics, err := r.st.AddLyrics(t.Context(), r.song.ID, "[verse]\nDer Zug rollt an", tc.stored)
		if err != nil {
			t.Fatal(err)
		}
		r.lyrics = lyrics
		take := r.done(1).Takes[0]
		r.entered()
		if got := r.w.listened()[i].req.Language; got != tc.sent {
			t.Fatalf("language %q sent as %q, want %q", tc.stored, got, tc.sent)
		}
		r.answer(workerapi.Alignment{Fidelity: 1}, nil)
		r.waitAlign(take.ID, store.AlignDone)
	}
}

func TestLines_NotWhileARecordingRenders(t *testing.T) {
	r := newLinesRig(t)
	id := r.record(2)
	r.waitSent(id)
	r.w.finish("w1", "one")
	first := r.recording(id).Takes[0]
	r.waitAlign(first.ID, store.AlignQueued)
	// The second take is polled on: the listening loop was woken for the first long ago, and left it waiting.
	polled := r.w.pollCount("w2")
	waittest.For(t, "polls of the second", func() bool { return r.w.pollCount("w2") >= polled+3 })
	if got := r.w.listened(); len(got) != 0 {
		t.Fatalf("listenings %+v while the recording renders, want none", got)
	}
	if got := r.take(first.ID); got.Align != store.AlignQueued {
		t.Fatalf("listening %q while the recording renders, want it waiting", got.Align)
	}

	// The end of the recording is what wakes the loop: nothing else happens from here on.
	r.w.finish("w2", "two")
	rec := r.waitStatus(id, store.RecordingDone)
	for _, want := range []string{"w1", "w2"} {
		if ref := r.entered(); ref != want {
			t.Fatalf("listening to %q, want %q", ref, want)
		}
		r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	}
	for _, take := range rec.Takes {
		r.waitAlign(take.ID, store.AlignDone)
	}
}

func TestLines_WorkerRenders_WaitedForWithoutEnd(t *testing.T) {
	r := newRig(t)
	r.w.info.Lines = true
	// Asked more often than a listening may run out of time: the worker's 503 passes by itself.
	r.o.MaxTries = 2
	r.q = r.queue()
	r.run(r.q)
	take := r.done(1).Takes[0]
	for range 5 {
		r.entered()
		r.answer(workerapi.Alignment{}, &StatusError{Code: 503, Message: "the Mac renders"})
	}
	r.entered()
	if got := r.take(take.ID); got.Align != store.AlignRunning {
		t.Fatalf("listening %q after the worker's 503s, want it asked again", got.Align)
	}
	r.answer(workerapi.Alignment{Fidelity: 0.5}, nil)
	if got := r.waitAlign(take.ID, store.AlignDone); got.Fidelity != 0.5 {
		t.Fatalf("take %+v", got)
	}
	if n := len(r.w.listened()); n != 6 {
		t.Fatalf("listenings %d, want 5 not taken and 1 answered", n)
	}
}

func TestCurrentTake_FollowsTheRanking(t *testing.T) {
	r := newLinesRig(t)
	rec := r.done(3)
	// Nobody has listened yet: the first take counts, as the queue's own pick.
	if got := r.currentTake(); got != rec.Takes[0].ID || rec.Led != rec.Takes[0].ID {
		t.Fatalf("current take %q, led %q, want the first take %q for both", got, rec.Led, rec.Takes[0].ID)
	}
	leader := rec.Takes[2].ID
	told := r.announced(func() bool {
		song, err := r.st.Song(context.Background(), r.song.ID)
		return err == nil && song.TakeID == leader
	})
	found := map[string]workerapi.Alignment{
		"w1": {Fidelity: 0.8, Extra: 0},
		"w2": {Fidelity: 1, Extra: 0.2},
		"w3": {Fidelity: 1, Extra: 0.1},
	}
	for range 3 {
		r.answer(found[r.entered()], nil)
	}
	waittest.Done(t, "the new current take told to the page", told)
	if got := r.recording(rec.ID); got.Led != leader || got.Takes[2].Reason != reasonWhole {
		t.Fatalf("recording %+v, want it to lead with its third take", got)
	}
	// Settled: asking again moves nothing.
	if changed, err := r.q.rank(t.Context(), rec.ID); err != nil || changed || r.currentTake() != leader {
		t.Fatalf("rank again: %v, %v, current take %q", changed, err, r.currentTake())
	}

	// A later recording does not take the song over, whatever its takes sing.
	later := r.done(1)
	if ref := r.entered(); ref != "w4" {
		t.Fatalf("listening to %q, want w4", ref)
	}
	r.answer(workerapi.Alignment{Fidelity: 1}, nil)
	waittest.For(t, "the later take leading its recording", func() bool { return r.take(later.Takes[0].ID).Reason == reasonWhole })
	if got := r.currentTake(); got != leader {
		t.Fatalf("current take %q after a later recording, want %q kept", got, leader)
	}
}

func TestCurrentTake_UserChose_RankingLeavesIt(t *testing.T) {
	for name, chosen := range map[string]int{
		// "Übernehmen" on the very take the queue had picked makes it the user's.
		"the take the queue picked": 0,
		"another take":              1,
	} {
		t.Run(name, func(t *testing.T) {
			r := newLinesRig(t)
			rec := r.done(3)
			if err := r.st.UseTake(t.Context(), r.song.ID, rec.Takes[chosen].ID); err != nil {
				t.Fatal(err)
			}
			leader := rec.Takes[2].ID
			// The notification that follows the ranking: by then it had its chance to move the take.
			ranked := r.announced(func() bool {
				take, err := r.st.Take(context.Background(), leader)
				return err == nil && take.Reason != ""
			})
			found := map[string]workerapi.Alignment{
				"w1": {Fidelity: 0.8, Extra: 0},
				"w2": {Fidelity: 1, Extra: 0.2},
				"w3": {Fidelity: 1, Extra: 0.1},
			}
			for range 3 {
				r.answer(found[r.entered()], nil)
			}
			waittest.Done(t, "the ranking told to the page", ranked)
			if got := r.currentTake(); got != rec.Takes[chosen].ID {
				t.Fatalf("current take %q after the ranking, want the user's %q", got, rec.Takes[chosen].ID)
			}
			if got := r.recording(rec.ID).Led; got != "" {
				t.Fatalf("led %q, want none once the user chose", got)
			}
		})
	}
}

func TestCurrentTake_PickedAfterTheRanking_Follows(t *testing.T) {
	// No aligner now, but the second take was listened to before the recording ends: the pick made at its end is
	// measured against reasons that stand already.
	r := newRig(t)
	r.run(r.q)
	id := r.record(2)
	r.waitSent(id)
	if err := r.st.SetLines(t.Context(), r.recording(id).Takes[1].ID, nil, 0.9, 0.3); err != nil {
		t.Fatal(err)
	}
	r.w.finish("w1", "one")
	r.w.finish("w2", "two")
	rec := r.waitStatus(id, store.RecordingDone)
	if rec.Takes[1].Reason != reasonMost {
		t.Fatalf("reasons %q and %q, want the second to lead", rec.Takes[0].Reason, rec.Takes[1].Reason)
	}
	if got := r.currentTake(); got != rec.Takes[1].ID || rec.Led != rec.Takes[1].ID {
		t.Fatalf("current take %q, led %q, want the leader %q", got, rec.Led, rec.Takes[1].ID)
	}
}

func TestStalePoll_KeepsTheLines(t *testing.T) {
	r := newRig(t)
	lines := []store.Line{{Index: 1, Text: "Der Zug rollt an", State: store.LineSure, Start: 1, End: 2}}
	// The poller holds the take as it read it before the listening ended, and writes it then.
	r.through = &hookStore{Store: r.st, audioUpdate: func(ctx context.Context, t store.Take) error {
		if err := r.st.SetLines(ctx, t.ID, lines, 1, 0.1); err != nil {
			return err
		}
		return r.st.SetReasons(ctx, map[string]string{t.ID: reasonWhole})
	}}
	r.q = r.queue()
	r.run(r.q)
	take := r.done(1).Takes[0]
	if take.Align != store.AlignDone || take.Fidelity != 1 || take.Extra != 0.1 || take.Reason != reasonWhole ||
		!slices.Equal(take.Lines, lines) {
		t.Fatalf("take %+v, want the lines, the shares and the reason kept", take)
	}
	if !take.HasAudio || take.Status != store.TakeDone {
		t.Fatalf("take %+v, want the poller's write stored too", take)
	}
}
