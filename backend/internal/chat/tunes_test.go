package chat

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

// fakeListener expects a file while arrives is set and until that closes; its Cancel is the store's.
type fakeListener struct {
	st *store.Store

	mu      sync.Mutex
	arrives chan struct{}
	// awaited receives when somebody begins to wait for the file.
	awaited chan struct{}
}

// expect makes the listener expect a file and returns what ends that.
func (f *fakeListener) expect() (arrived func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.arrives, f.awaited = make(chan struct{}), make(chan struct{}, 1)
	return sync.OnceFunc(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		close(f.arrives)
		f.arrives = nil
	})
}

func (f *fakeListener) Listen(context.Context, string, string, io.Reader, string) (string, error) {
	return "", errors.New("not used by the conversation")
}

func (f *fakeListener) Cancel(ctx context.Context, songID, tuneID string) error {
	_, err := f.st.CancelTunes(ctx, songID, tuneID)
	return err
}

func (f *fakeListener) Expect(string) {}

func (f *fakeListener) Expected(string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.arrives != nil
}

func (f *fakeListener) Await(ctx context.Context, _ string) error {
	f.mu.Lock()
	arrives, awaited := f.arrives, f.awaited
	f.mu.Unlock()
	if arrives == nil {
		return nil
	}
	awaited <- struct{}{}
	select {
	case <-arrives:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// tune drops a tune on the song; ready says that it was listened to and is the song's.
func (e *env) tune(songID, name string, ready bool) store.Tune {
	e.t.Helper()
	ctx := e.t.Context()
	tune, err := e.st.AddTune(ctx, store.Tune{SongID: songID, Name: name, File: "tunes/x.mp3"})
	if err != nil {
		e.t.Fatal(err)
	}
	if ready {
		tune.Score, tune.Seconds = "X:1", 201
		if err := e.st.FinishTune(ctx, tune); err != nil {
			e.t.Fatal(err)
		}
	}
	if tune, err = e.st.Tune(ctx, tune.ID); err != nil {
		e.t.Fatal(err)
	}
	return tune
}

// A song begun with a tune: its first recording is asked for only once the file is there.
func TestFirstTurn_waitsForTheTune(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolWriteSong, `{"idea":"ein Lied übers Heimkommen"}`)),
		says("Ich höre mir die Melodie an und nehme dann auf."),
	))
	arrived := e.tunes.expect()
	s := e.song()
	e.say(s.ID, "Ein Lied übers Heimkommen auf diese Melodie")
	waittest.Recv(t, "the recording to wait for the file", e.tunes.awaited)
	if got := e.rec.recordings(); len(got) != 0 {
		t.Fatalf("recorded before the file was there: %+v", got)
	}
	// The song itself is there to read meanwhile.
	if got, want := kinds(e.thread(s.ID)), "user names lyrics style"; got != want {
		t.Errorf("thread while waiting %q, want %q", got, want)
	}
	e.tune(s.ID, "Autobahn.mp3", false)
	arrived()

	e.answered(s.ID, store.ItemAssistant, 1)
	if got := e.rec.recordings(); len(got) != 1 {
		t.Fatalf("recordings %+v, want one", got)
	}
	if d := e.studio.drafts[0]; d.Tune == nil || d.Tune.Seconds != 0 {
		t.Errorf("the draft was not told of a tune of unknown length: %+v", d.Tune)
	}
	reqs := e.llm.requests()
	if msg := lastUser(e, 0); !strings.Contains(msg, "Tune just being dropped: ") {
		t.Errorf("the model does not know a tune is arriving:\n%s", msg)
	}
	if res := toolResults(reqs[1]); len(res) != 1 || !strings.Contains(res[0], `follows the melody of "Autobahn.mp3" and starts by itself once`) {
		t.Errorf("function result %q", res)
	}
}

func TestFirstTurn_stoppedWhileWaitingForTheTune(t *testing.T) {
	e := newEnv(t, script(does(call(toolWriteSong, `{"idea":"Regen"}`))))
	e.tunes.expect()
	s := e.song()
	e.say(s.ID, "Regen")
	waittest.Recv(t, "the recording to wait for the file", e.tunes.awaited)
	e.chat.Cancel(s.ID)
	if got := e.rec.recordings(); len(got) != 0 {
		t.Errorf("recorded after the stop: %+v", got)
	}
	if got, want := kinds(e.thread(s.ID)), "user names lyrics style note"; got != want {
		t.Errorf("thread %q, want %q", got, want)
	}
}

func TestTuneFunctions(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolMoveMelody, `{"octaves":1}`), call(toolMoveMelody, `{"octaves":1}`), call(toolMoveMelody, `{"octaves":3}`),
			call(toolMoveMelody, `{}`), call(toolChangeLyrics, `{"instruction":"kürzer"}`), call(toolChangeStyle, `{"instruction":"wärmer"}`),
			call(toolRecord, `{}`)),
		says("Eine Oktave höher, ich nehme auf."),
		does(call(toolFollowTune, `{"follow":false}`), call(toolFollowTune, `{"follow":false}`), call(toolMoveMelody, `{"octaves":0}`),
			call(toolRecord, `{}`)),
		says("Ohne die Melodie."),
		does(call(toolFollowTune, `{"follow":true}`), call(toolFollowTune, `{"follow":true}`), call(toolFollowTune, `{}`)),
		says("Wieder mit."),
	))
	s, _, _ := e.written()
	tune := e.tune(s.ID, "Autobahn.mp3", true)

	expect := func(request int, wants ...string) {
		t.Helper()
		res := toolResults(e.llm.requests()[request])
		if len(res) != len(wants) {
			t.Fatalf("function results %q, want %d", res, len(wants))
		}
		for i, want := range wants {
			if !strings.Contains(res[i], want) {
				t.Errorf("function result %d %q lacks %q", i, res[i], want)
			}
		}
	}

	e.say(s.ID, "Eine Oktave höher bitte und nimm auf")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if msg := lastUser(e, 0); !strings.Contains(msg, "Tune: \"Autobahn.mp3\", 3:21 long; new recordings follow its melody, sung as high as in it\n") {
		t.Errorf("the model does not know the tune:\n%s", msg)
	}
	if th.Tunes[0].Octaves != 1 || len(e.rec.recordings()) != 1 {
		t.Errorf("tune %+v, recordings %+v", th.Tunes[0], e.rec.recordings())
	}
	expect(1, "HIGHER", "Nothing changed", "NOT DONE", "NOT DONE", "on a card", "on a card", `follows the melody of "Autobahn.mp3"`)
	if l, st := e.studio.lyrics[0], e.studio.styles[0]; l.Tune == nil || l.Tune.Seconds != 201 || st.Tune == nil || st.Tune.Seconds != 201 {
		t.Errorf("the studio was not told of the tune: %+v, %+v", l.Tune, st.Tune)
	}

	e.say(s.ID, "Jetzt ohne die Melodie")
	th = e.answered(s.ID, store.ItemAssistant, 2)
	if th.Song.TuneID != "" || len(e.rec.recordings()) != 2 {
		t.Errorf("song %+v, recordings %+v", th.Song, e.rec.recordings())
	}
	expect(3, "no longer follows", "Nothing changed", "NOT DONE", "Recording started")
	if res := toolResults(e.llm.requests()[3]); strings.Contains(res[3], "melody") {
		t.Errorf("a recording without a tune claims one: %q", res[3])
	}

	e.say(s.ID, "Doch wieder mit")
	th = e.answered(s.ID, store.ItemAssistant, 3)
	if th.Song.TuneID != tune.ID {
		t.Errorf("the tune was not put back: %+v", th.Song)
	}
	expect(5, "again", "already follows", "NOT DONE")
}

// Without the tune also means without the one still listened to, which would take the song over later.
func TestFollowTune_whileListening(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolFollowTune, `{"follow":true}`), call(toolMoveMelody, `{"octaves":1}`), call(toolFollowTune, `{"follow":false}`),
			call(toolFollowTune, `{"follow":true}`)),
		says("Ohne."),
	))
	s, _, _ := e.written()
	e.tune(s.ID, "Autobahn.mp3", false)
	e.say(s.ID, "Doch ohne die Melodie")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if th.Tunes[0].Status != store.TuneCancelled || th.Song.TuneID != "" {
		t.Errorf("tune %+v, song %+v", th.Tunes[0], th.Song)
	}
	res := toolResults(e.llm.requests()[1])
	for i, want := range []string{"still listening", "NOT DONE", "no longer follows", "NOT DONE: there is no tune"} {
		if !strings.Contains(res[i], want) {
			t.Errorf("function result %d %q lacks %q", i, res[i], want)
		}
	}
}

// Off means off for a recording that waits as well, also when the song has an older tune it could fall back to.
func TestFollowTune_offForAWaitingRecording(t *testing.T) {
	e := newEnv(t, script(does(call(toolFollowTune, `{"follow":false}`)), says("Ohne.")))
	s, lyrics, style := e.written()
	older, _ := e.tune(s.ID, "old.mp3", false), e.tune(s.ID, "new.mp3", false)
	rec, err := e.st.AddRecording(t.Context(), s.ID, lyrics.ID, style.ID, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	older.Score = "X:1"
	if err := e.st.FinishTune(t.Context(), older); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "Doch ohne die Melodie")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, err := e.st.Recording(t.Context(), rec.ID); err != nil || got.TuneID != "" || th.Song.TuneID != "" {
		t.Errorf("the waiting recording follows %q, the song %q (%v), want neither to follow one", got.TuneID, th.Song.TuneID, err)
	}
}

func TestStand_tune(t *testing.T) {
	tune := func(id, status string) store.Tune {
		return store.Tune{ID: id, Name: id + ".mp3", Status: status, Seconds: 65}
	}
	rec := func(tuneID string) []store.Recording {
		return []store.Recording{{ID: "r", TuneID: tuneID, Status: store.RecordingDone}}
	}
	down := tune("a", store.TuneReady)
	down.Octaves = -1
	for name, tc := range map[string]struct {
		th       store.Thread
		arriving bool
		want     []string
	}{
		"none": {store.Thread{Recordings: rec("")}, false, []string{"Tune: none\n", "that count\n"}},
		"followed, sung lower": {store.Thread{Song: store.Song{TuneID: "a"}, Tunes: []store.Tune{down}, Recordings: rec("")}, false,
			[]string{`Tune: "a.mp3", 1:05 long; new recordings follow its melody, sung 1 octave(s) LOWER`, "; made without the tune"}},
		"moved since": {store.Thread{Song: store.Song{TuneID: "a"}, Tunes: []store.Tune{down}, Recordings: rec("a")}, false,
			[]string{"; sung higher or lower than the tune is set to now"}},
		"a newer one": {store.Thread{Song: store.Song{TuneID: "a"}, Recordings: rec("b"),
			Tunes: []store.Tune{tune("a", store.TuneReady), tune("b", store.TuneListening)}}, false,
			[]string{`Newer tune: "b.mp3"`, "Latest recording: done, made from the text and style that count\n"}},
		"replaced": {store.Thread{Song: store.Song{TuneID: "b"}, Recordings: rec("a"),
			Tunes: []store.Tune{tune("a", store.TuneReady), tune("b", store.TuneReady)}}, false, []string{"; made after another tune"}},
		"listening": {store.Thread{Tunes: []store.Tune{tune("a", store.TuneListening)}}, false, []string{"still listening to it. A recording waits"}},
		"taken off": {store.Thread{Tunes: []store.Tune{tune("a", store.TuneReady)}, Recordings: rec("a")}, false,
			[]string{`none followed; there is "a.mp3"`, "; made after a tune the song no longer follows"}},
		"failed":   {store.Thread{Tunes: []store.Tune{tune("a", store.TuneFailed)}}, false, []string{"could not listen to"}},
		"stopped":  {store.Thread{Tunes: []store.Tune{tune("a", store.TuneCancelled)}}, false, []string{"Tune: none\n"}},
		"arriving": {store.Thread{}, true, []string{"Tune just being dropped: "}},
	} {
		got := stand(tc.th, around{arriving: tc.arriving})
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: stand lacks %q:\n%s", name, want, got)
			}
		}
	}
}

var _ api.Listener = (*fakeListener)(nil)
