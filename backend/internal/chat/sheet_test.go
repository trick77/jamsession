package chat

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// lazy answers with the steps in order. Each is made when its turn comes, from the request it answers, so a step
// can use what an earlier function result said.
func lazy(steps ...func(llmwire.ChatRequest) *llmwire.ChatResponse) func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
	var mu sync.Mutex
	return func(_ context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(steps) == 0 {
			return nil, errors.New("fake: script exhausted")
		}
		step := steps[0]
		steps = steps[1:]
		return step(req), nil
	}
}

func fixed(resp *llmwire.ChatResponse) func(llmwire.ChatRequest) *llmwire.ChatResponse {
	return func(llmwire.ChatRequest) *llmwire.ChatResponse { return resp }
}

var sheetIDInResult = regexp.MustCompile(`\(sheet id ([^)]+)\)`)

// lastSheetID is the sheet id the newest function result of a request names.
func lastSheetID(req llmwire.ChatRequest) string {
	res := toolResults(req)
	if len(res) == 0 {
		return ""
	}
	m := sheetIDInResult.FindStringSubmatch(res[len(res)-1])
	if m == nil {
		return ""
	}
	return m[1]
}

func TestLookUpStyle(t *testing.T) {
	const query = "Nachtzug nach Chur von den Gleisarbeitern"
	e := newFullEnv(t, lazy(
		fixed(does(call(toolLookUpStyle, `{"query":"`+query+`","song":true}`))),
		func(req llmwire.ChatRequest) *llmwire.ChatResponse {
			return does(call(toolChangeStyle, `{"instruction":"so soll es klingen","sheet":"`+lastSheetID(req)+`"}`))
		},
		fixed(says("Der neue Stil liegt bereit.")),
	))
	e.studio.sheet = func(sh *studio.Sheet) { sh.Kind = store.SheetSong }
	s, _, style := e.written()
	e.say(s.ID, "Mach es im Stil von Nachtzug nach Chur von den Gleisarbeitern")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user sheet style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	// The web is never asked by itself: the sheet is written from what the model knows.
	if got := e.search.asked(); len(got) != 0 {
		t.Errorf("searches %q, want none", got)
	}
	asked := e.studio.sheetRequests()
	if len(asked) != 1 || asked[0].SongID != s.ID || asked[0].Query != query || len(asked[0].Results) != 0 {
		t.Fatalf("sheet requests %+v, want one for the query, without pages", asked)
	}
	if len(th.Sheets) != 1 {
		t.Fatalf("sheets in the thread %d, want 1", len(th.Sheets))
	}
	sheet := th.Sheets[0]
	if sheet.SongID != s.ID || sheet.Kind != store.SheetSong || sheet.Name != query || sheet.Key != store.SheetKey(query) ||
		sheet.Summary != "Calm and wide." || sheet.Traits != theTraits || !sheet.Known || len(sheet.Sources) != 0 || sheet.Saved {
		t.Errorf("stored sheet %+v", sheet)
	}
	if th.Items[1].Ref != sheet.ID {
		t.Errorf("the sheet card shows %q, want %q", th.Items[1].Ref, sheet.ID)
	}

	reqs := e.llm.requests()
	looked := toolResults(reqs[1])
	if len(looked) != 1 || !strings.Contains(looked[0], "(sheet id "+sheet.ID+")") || !strings.Contains(looked[0], sheet.Summary) ||
		!strings.Contains(looked[0], `now call change_style with sheet "`+sheet.ID+`"`) ||
		strings.Contains(looked[0], "guess") || strings.Contains(looked[0], "not known") {
		t.Errorf("look-up result %q", looked)
	}
	// The sheet reaches the studio and the style that comes of it names it.
	if len(e.studio.styles) != 1 {
		t.Fatalf("style changes %d, want 1", len(e.studio.styles))
	}
	if st := e.studio.styles[0]; st.Sheet == nil || st.Sheet.ID != sheet.ID || st.Sheet.Traits != theTraits || st.Style.Caption != style.Caption {
		t.Errorf("style request %+v", st)
	}
	if len(th.Styles) != 2 || th.Styles[1].SheetID != sheet.ID || th.Styles[0].SheetID != "" {
		t.Errorf("styles %+v", th.Styles)
	}
	if res := toolResults(reqs[2]); len(res) != 2 || !strings.Contains(res[1], `written from the style sheet "`+query+`"`) ||
		!strings.Contains(res[1], "does NOT count yet") {
		t.Errorf("change result %q", res)
	}
	client := llmwire.New(llmwire.Config{})
	for i, req := range reqs {
		if _, err := client.Validate(req); err != nil {
			t.Errorf("the registry refuses request %d: %v", i, err)
		}
	}
}

// lookUps answers one message per query with a look-up of it.
func lookUps(queries ...string) func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
	var steps []*llmwire.ChatResponse
	for _, q := range queries {
		steps = append(steps, does(call(toolLookUpStyle, q)), says("Gefunden."))
	}
	return script(steps...)
}

// A reference is written once. Every song after that finds it, however the name is spelt, and nothing is asked.
func TestLookUpStyle_keptIsFoundAgain(t *testing.T) {
	e := newFullEnv(t, lookUps(`{"query":"Die Gleisarbeiter"}`, `{"query":" die GLEISARBEITER! "}`, `{"query":" "}`))
	first, _, _ := e.written()
	e.say(first.ID, "wie die Gleisarbeiter")
	made := e.answered(first.ID, store.ItemAssistant, 1).Sheets[0]

	second, _, _ := e.written()
	e.say(second.ID, "wie die Gleisarbeiter")
	th := e.answered(second.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user sheet assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if len(th.Sheets) != 1 || th.Sheets[0].ID != made.ID {
		t.Fatalf("the second song shows %+v, want the reference of the first, %s", th.Sheets, made.ID)
	}
	if n := len(e.studio.sheetRequests()); n != 1 {
		t.Errorf("style sheets written %d, want the one of the first song", n)
	}
	if all, _ := e.st.Sheets(t.Context()); len(all) != 1 || !all[0].UsedAt.After(made.UsedAt) && !all[0].UsedAt.Equal(made.UsedAt) {
		t.Errorf("references %+v, want the one, used again", all)
	}
	if res := toolResults(e.llm.requests()[3]); len(res) != 1 || !strings.Contains(res[0], "(sheet id "+made.ID+")") {
		t.Errorf("result %q", res)
	}

	// Nothing to look up is refused before anything is asked.
	e.say(second.ID, "und jetzt?")
	e.answered(second.ID, store.ItemAssistant, 2)
	if res := toolResults(e.llm.requests()[5]); len(res) != 1 || !strings.Contains(res[0], "NOT DONE: nothing to look up") {
		t.Errorf("result %q", res)
	}
}

// The model names what it described in its own spelling. What is kept under that name is found by it, and the
// wording that was asked for leads there from then on.
func TestLookUpStyle_anotherWordingLeadsToTheSame(t *testing.T) {
	e := newFullEnv(t, lookUps(`{"query":"Gleisarbeiter"}`, `{"query":"gleisarbeiter"}`, `{"query":"die Band Gleisarbeiter"}`, `{"query":"die band gleisarbeiter"}`))
	e.studio.sheet = func(sh *studio.Sheet) { sh.Name = "Die Gleisarbeiter" }
	s, _, _ := e.written()
	for i := range 4 {
		e.say(s.ID, "wie die Gleisarbeiter")
		e.answered(s.ID, store.ItemAssistant, i+1)
	}
	all, err := e.st.Sheets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Name != "Die Gleisarbeiter" || all[0].Key != "die gleisarbeiter" ||
		!slices.Equal(all[0].Aliases, []string{"gleisarbeiter", "die band gleisarbeiter"}) {
		t.Fatalf("references %+v, want one under the model's name, found by both wordings", all)
	}
	// Written for the first wording, and once more for the third, which nothing led from yet.
	var queries []string
	for _, r := range e.studio.sheetRequests() {
		queries = append(queries, r.Query)
	}
	if want := []string{"Gleisarbeiter", "die Band Gleisarbeiter"}; !slices.Equal(queries, want) {
		t.Errorf("style sheets written for %q, want %q", queries, want)
	}
}

// A song the model does not know is described as its artist. The model is told, and the song's wording does not
// lead to the artist: the song can still be looked up for itself.
func TestLookUpStyle_unknownSongIsItsArtist(t *testing.T) {
	const song = `{"query":"Nachtzug nach Chur von den Gleisarbeitern","song":true}`
	e := newFullEnv(t, lookUps(song, song))
	e.studio.sheet = func(sh *studio.Sheet) { sh.Name = "Die Gleisarbeiter" }
	s, _, _ := e.written()
	for i := range 2 {
		e.say(s.ID, "wie Nachtzug nach Chur")
		e.answered(s.ID, store.ItemAssistant, i+1)
	}
	all, err := e.st.Sheets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Kind != store.SheetArtist || all[0].Name != "Die Gleisarbeiter" || len(all[0].Aliases) != 0 {
		t.Fatalf("references %+v, want the artist alone, without the song's wording", all)
	}
	if n := len(e.studio.sheetRequests()); n != 2 {
		t.Errorf("style sheets written %d, want one per asking: the song is not kept", n)
	}
	for _, i := range []int{1, 3} {
		if res := toolResults(e.llm.requests()[i]); len(res) != 1 || !strings.Contains(res[0], "The song itself is not known") ||
			!strings.Contains(res[0], `How "Die Gleisarbeiter" sounds`) {
			t.Errorf("result %q does not say that the artist is described", res)
		}
	}
	if got := e.search.asked(); len(got) != 0 {
		t.Errorf("searches %q, want none", got)
	}
}

// What the model only guesses at is kept as a guess and said to be one; reading it up is the person's choice.
func TestLookUpStyle_aGuessIsSaid(t *testing.T) {
	e := newFullEnv(t, lookUps(`{"query":"Die Gleisarbeiter"}`, `{"query":"Die Gleisarbeiter"}`))
	e.studio.sheet = func(sh *studio.Sheet) { sh.Known = false }
	s, _, _ := e.written()
	e.say(s.ID, "wie die Gleisarbeiter")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if len(th.Sheets) != 1 || th.Sheets[0].Known {
		t.Fatalf("sheets %+v, want one kept as a guess", th.Sheets)
	}
	if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "This is a guess") || !strings.Contains(res[0], `"Search the web"`) {
		t.Errorf("result %q does not say it is a guess", res)
	}
	if got := e.search.asked(); len(got) != 0 {
		t.Errorf("searches %q, want none", got)
	}
	// Found again it is not news any more.
	e.say(s.ID, "nochmal")
	e.answered(s.ID, store.ItemAssistant, 2)
	if res := toolResults(e.llm.requests()[3]); len(res) != 1 || strings.Contains(res[0], "guess") {
		t.Errorf("result for a kept guess %q", res)
	}
}

// A band the model does not know may come back as the genre it guesses at. The guess stays under the band's name:
// it neither becomes what the genre is kept as, nor the band another name for a genre that is known.
func TestLookUpStyle_aGuessStaysUnderWhatWasAsked(t *testing.T) {
	for name, kept := range map[string]bool{"no such genre kept": false, "the genre is kept": true} {
		t.Run(name, func(t *testing.T) {
			e := newFullEnv(t, lookUps(`{"query":"Die Gleisarbeiter"}`))
			e.studio.sheet = func(sh *studio.Sheet) { sh.Kind, sh.Name, sh.Known = store.SheetGenre, "Indie Rock", false }
			var genre store.Sheet
			if kept {
				var err error
				genre, err = e.st.AddSheet(t.Context(), store.Sheet{Kind: store.SheetGenre, Name: "Indie Rock", Summary: "Calm.", Traits: theTraits, Known: true})
				if err != nil {
					t.Fatal(err)
				}
			}
			s, _, _ := e.written()
			e.say(s.ID, "wie die Gleisarbeiter")
			th := e.answered(s.ID, store.ItemAssistant, 1)
			if len(th.Sheets) != 1 || th.Sheets[0].Name != "Die Gleisarbeiter" || th.Sheets[0].Known || th.Sheets[0].ID == genre.ID {
				t.Fatalf("sheets %+v, want the guess under the name asked for", th.Sheets)
			}
			if got, ok, _ := e.st.FindSheet(t.Context(), store.SheetKey("Indie Rock")); ok != kept || ok && (got.ID != genre.ID || len(got.Aliases) != 0) {
				t.Errorf("under the genre's name: %+v, %v", got, ok)
			}
		})
	}
}

func TestLookUpStyle_studioFails(t *testing.T) {
	e := newFullEnv(t, script(does(call(toolLookUpStyle, `{"query":"Die Gleisarbeiter"}`))))
	e.studio.sheetErr = errors.New("upstream down")
	s, _, _ := e.written()
	e.say(s.ID, "wie die Gleisarbeiter")
	th := e.answered(s.ID, store.ItemNote, 1)
	if got, want := kinds(th), "user note"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if all, _ := e.st.Sheets(t.Context()); len(th.Sheets) != 0 || len(all) != 0 {
		t.Errorf("a sheet was stored: %+v", all)
	}
}

// An artist kept without their article is found by the whole name; a genre is no act.
func TestReference_article(t *testing.T) {
	e := newFullEnv(t, script())
	for kind, name := range map[string]string{store.SheetArtist: "toten hosen", store.SheetGenre: "soul"} {
		if _, err := e.st.AddSheet(t.Context(), store.Sheet{Kind: kind, Name: name, Summary: "s", Traits: "loud"}); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]string{"Die Toten Hosen": "toten hosen", "The Soul": "", "Die Ärzte": ""} {
		sh, ok, err := e.chat.findSheet(t.Context(), store.SheetKey(query))
		if err != nil {
			t.Fatal(err)
		}
		if ok != (want != "") || sh.Name != want {
			t.Errorf("%s: found %v %q, want %q", query, ok, sh.Name, want)
		}
	}
}

func TestReadUp(t *testing.T) {
	guess := func(e *env, kind, name string) store.Sheet {
		t.Helper()
		sh, err := e.st.AddSheet(t.Context(), store.Sheet{Kind: kind, Name: name, Summary: "Vague.", Traits: "some kind of rock music, probably"})
		if err != nil {
			t.Fatal(err)
		}
		return sh
	}

	t.Run("read from the pages found", func(t *testing.T) {
		e := newFullEnv(t, script())
		e.studio.sheet = func(sh *studio.Sheet) { sh.Kind, sh.Name, sh.Known = store.SheetSong, "Another Name", false }
		sh := guess(e, store.SheetSong, "Nachtzug nach Chur by Die Gleisarbeiter")
		got, err := e.chat.ReadUp(t.Context(), sh.ID)
		if err != nil {
			t.Fatal(err)
		}
		// A song is searched twice: how it sounds, and the song itself.
		if asked, want := e.search.asked(), []string{sh.Name + searchSuffix, sh.Name}; !slices.Equal(asked, want) {
			t.Errorf("searches %q, want %q", asked, want)
		}
		if reqs := e.studio.sheetRequests(); len(reqs) != 1 || reqs[0].Query != sh.Name || len(reqs[0].Results) != 2*perSearch {
			t.Errorf("sheet requests %+v, want one with %d pages of each search", reqs, perSearch)
		}
		// Its name and key stay; what it says is new, and read from pages it is no guess.
		if got.ID != sh.ID || got.Name != sh.Name || got.Key != sh.Key || got.Kind != store.SheetSong || got.Summary != "Calm and wide." ||
			got.Traits != theTraits || !got.Known || len(got.Sources) != 2*perSearch ||
			got.Sources[0] != (store.Source{Title: "Seite eins", URL: "https://example.org/1"}) {
			t.Errorf("read up: %+v", got)
		}
	})

	// Pages that say too little about a song make the model describe its artist. Under the song's name that would
	// be kept as how the song sounds.
	t.Run("a song does not become its artist", func(t *testing.T) {
		e := newFullEnv(t, script())
		e.studio.sheet = func(sh *studio.Sheet) { sh.Kind, sh.Name = store.SheetArtist, "Die Gleisarbeiter" }
		sh := guess(e, store.SheetSong, "Nachtzug nach Chur by Die Gleisarbeiter")
		if _, err := e.chat.ReadUp(t.Context(), sh.ID); !errors.Is(err, api.ErrNothingFound) {
			t.Fatalf("ReadUp: %v, want ErrNothingFound", err)
		}
		if got, _ := e.st.Sheet(t.Context(), sh.ID); got.Kind != store.SheetSong || got.Summary != "Vague." || got.Known || len(got.Sources) != 0 {
			t.Errorf("the reference changed: %+v", got)
		}
	})

	// A band guessed at as a genre is an artist once pages say so: only a song is held to its kind.
	t.Run("a guess of the wrong kind is put right", func(t *testing.T) {
		e := newFullEnv(t, script())
		e.studio.sheet = func(sh *studio.Sheet) { sh.Kind = store.SheetArtist }
		sh := guess(e, store.SheetGenre, "Die Gleisarbeiter")
		got, err := e.chat.ReadUp(t.Context(), sh.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Kind != store.SheetArtist || !got.Known || got.Summary != "Calm and wide." {
			t.Errorf("read up: %+v", got)
		}
	})

	// A name kept as it was typed gets its official spelling, but never another reference's name.
	t.Run("the name is put right", func(t *testing.T) {
		const artist, song, genre = store.SheetArtist, store.SheetSong, store.SheetGenre
		for name, tc := range map[string]struct{ was, kept, kind, written, asked, other, want string }{
			"capitals":             {artist, "die toten hosen", artist, "Die Toten Hosen", "", "", "Die Toten Hosen"},
			"the whole name":       {artist, "toten hosen", artist, "Die Toten Hosen", "", "", "Die Toten Hosen"},
			"another artist":       {artist, "toten hosen", artist, "Die Ärzte", "", "", "toten hosen"},
			"a name already taken": {artist, "toten hosen", artist, "Die Toten Hosen", "Toten Hosen", "Die Toten Hosen", "Toten Hosen"},
			"a longer name":        {artist, "queen", artist, "Queen Latifah", "Queen", "", "Queen"},
			"a song and its band":  {song, "highway to hell", song, "Highway to Hell by AC/DC", "Highway to Hell", "", "Highway to Hell"},
			"a genre, not a band":  {genre, "soul", artist, "The Soul", "Soul", "", "Soul"},
		} {
			e := newFullEnv(t, script())
			e.studio.sheet = func(sh *studio.Sheet) { sh.Kind, sh.Name, sh.Asked = tc.kind, tc.written, tc.asked }
			if tc.other != "" {
				guess(e, artist, tc.other)
			}
			sh := guess(e, tc.was, tc.kept)
			got, err := e.chat.ReadUp(t.Context(), sh.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tc.want || got.Key != store.SheetKey(tc.want) {
				t.Errorf("%s: name %q, key %q, want %q", name, got.Name, got.Key, tc.want)
			}
		}
	})

	t.Run("an artist is searched once", func(t *testing.T) {
		e := newFullEnv(t, script())
		sh := guess(e, store.SheetArtist, "Die Gleisarbeiter")
		if _, err := e.chat.ReadUp(t.Context(), sh.ID); err != nil {
			t.Fatal(err)
		}
		if asked := e.search.asked(); !slices.Equal(asked, []string{sh.Name + searchSuffix}) {
			t.Errorf("searches %q", asked)
		}
	})

	for name, tc := range map[string]struct {
		search *fakeSearcher
		want   error
	}{
		"no search":     {nil, api.ErrNoSearch},
		"search fails":  {&fakeSearcher{err: errors.New("quota")}, api.ErrNothingFound},
		"nothing found": {&fakeSearcher{}, api.ErrNothingFound},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnvWith(t, script(), nil, tc.search)
			sh := guess(e, store.SheetArtist, "Die Gleisarbeiter")
			if _, err := e.chat.ReadUp(t.Context(), sh.ID); !errors.Is(err, tc.want) {
				t.Fatalf("ReadUp: %v, want %v", err, tc.want)
			}
			// The reference stays as it was, and nothing is written from no pages.
			if got, err := e.st.Sheet(t.Context(), sh.ID); err != nil || got.Summary != "Vague." || got.Known {
				t.Errorf("the reference after a search that gave nothing: %+v, %v", got, err)
			}
			if n := len(e.studio.sheetRequests()); n != 0 {
				t.Errorf("style sheets written %d, want none", n)
			}
		})
	}

	t.Run("an unknown reference", func(t *testing.T) {
		e := newFullEnv(t, script())
		if _, err := e.chat.ReadUp(t.Context(), "nope"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("ReadUp: %v, want ErrNotFound", err)
		}
	})

	t.Run("the studio fails", func(t *testing.T) {
		e := newFullEnv(t, script())
		e.studio.sheetErr = errors.New("upstream down")
		sh := guess(e, store.SheetArtist, "Die Gleisarbeiter")
		if _, err := e.chat.ReadUp(t.Context(), sh.ID); err == nil {
			t.Fatal("ReadUp succeeded although the studio failed")
		}
		if got, _ := e.st.Sheet(t.Context(), sh.ID); got.Summary != "Vague." {
			t.Errorf("the reference was rewritten: %+v", got)
		}
	})
}

func TestWriteSong_inTheStyleOf(t *testing.T) {
	t.Run("like is looked up first", func(t *testing.T) {
		e := newFullEnv(t, script(
			does(call(toolWriteSong, `{"idea":"Heimkommen","like":"Die Gleisarbeiter"}`)),
			says("Ich habe den Song geschrieben."),
		))
		s := e.song()
		e.say(s.ID, "Ein Lied übers Heimkommen, wie die Gleisarbeiter")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if got, want := kinds(th), "user sheet names lyrics style assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		if got := e.search.asked(); len(got) != 0 {
			t.Errorf("searches %q, want none", got)
		}
		sheet := th.Sheets[0]
		if d := e.studio.drafts[0]; d.Sheet == nil || d.Sheet.ID != sheet.ID || d.Sheet.Traits != theTraits {
			t.Errorf("draft request sheet %+v", d.Sheet)
		}
		if th.Styles[0].SheetID != sheet.ID || th.Song.StyleID != th.Styles[0].ID {
			t.Errorf("style %+v, song %+v", th.Styles[0], th.Song)
		}
		if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], `How "Die Gleisarbeiter" sounds is on a card`) ||
			!strings.Contains(res[0], "first recording has started") {
			t.Errorf("result %q", res)
		}
	})

	t.Run("a look-up that fails does not stop the song", func(t *testing.T) {
		e := newFullEnv(t, script(
			does(call(toolWriteSong, `{"idea":"Heimkommen","like":"Nachtzug nach Chur","like_is_song":true}`)),
			says("Ich habe den Song geschrieben."),
		))
		e.studio.sheetErr = errors.New("upstream down")
		s := e.song()
		e.say(s.ID, "Ein Lied wie Nachtzug nach Chur")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if got, want := kinds(th), "user names lyrics style assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		if e.studio.drafts[0].Sheet != nil || th.Styles[0].SheetID != "" {
			t.Errorf("draft sheet %+v, style %+v", e.studio.drafts[0].Sheet, th.Styles[0])
		}
		if res := toolResults(e.llm.requests()[1]); !strings.Contains(res[0], "could NOT be looked up") {
			t.Errorf("result %q", res)
		}
		if len(e.rec.recordings()) != 1 {
			t.Errorf("recordings %d", len(e.rec.recordings()))
		}
	})

	t.Run("a kept reference needs no look-up", func(t *testing.T) {
		e := newFullEnv(t, script(
			does(call(toolWriteSong, `{"idea":"Heimkommen","sheet":"mein sommerstil"}`)),
			says("Ich habe den Song geschrieben."),
		))
		kept := e.keptSheet("Mein Sommerstil")
		s := e.song()
		e.say(s.ID, "Ein Lied übers Heimkommen in meinem Sommerstil")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if got, want := kinds(th), "user names lyrics style assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		if len(e.search.asked()) != 0 || len(e.studio.sheetRequests()) != 0 {
			t.Errorf("looked up although the reference is kept: %q", e.search.asked())
		}
		if d := e.studio.drafts[0]; d.Sheet == nil || d.Sheet.ID != kept.ID {
			t.Errorf("draft request sheet %+v", d.Sheet)
		}
		if th.Styles[0].SheetID != kept.ID {
			t.Errorf("style %+v", th.Styles[0])
		}
		// The kept references are named to the model, so it can pass one without asking.
		first := e.llm.requests()[0]
		if msg := first.Messages[len(first.Messages)-1].Text; !strings.Contains(msg, `Style sheets kept from other songs: "Mein Sommerstil"`) {
			t.Errorf("the model is not shown the kept references:\n%s", msg)
		}
	})

	t.Run("a sheet that is none is looked up under that name", func(t *testing.T) {
		e := newFullEnv(t, script(
			does(call(toolWriteSong, `{"idea":"Heimkommen","sheet":"Die Gleisarbeiter"}`)),
			says("Ich habe den Song geschrieben."),
		))
		s := e.song()
		e.say(s.ID, "Ein Lied übers Heimkommen")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if got, want := kinds(th), "user sheet names lyrics style assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		if e.studio.sheets[0].Query != "Die Gleisarbeiter" || th.Styles[0].SheetID != th.Sheets[0].ID {
			t.Errorf("sheet request %+v, style %+v", e.studio.sheets[0], th.Styles[0])
		}
	})
}

// keptSheet is a reference looked up for another song.
func (e *env) keptSheet(name string) store.Sheet {
	e.t.Helper()
	other := e.song()
	sh, err := e.st.AddSheet(e.t.Context(), store.Sheet{SongID: other.ID, Kind: store.SheetGenre, Name: name, Summary: "Sounds like summer.",
		Traits: "Sunny surf pop, jangly guitar", Known: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return sh
}

func TestSheetResolution(t *testing.T) {
	e := newFullEnv(t, lazy(
		fixed(does(call(toolLookUpStyle, `{"query":"Sommer in Chur"}`))),
		fixed(does(
			call(toolChangeStyle, `{"instruction":"a","sheet":"MEIN SOMMERSTIL"}`), // a kept one, whatever the case
			call(toolChangeStyle, `{"instruction":"b","sheet":"sommer in chur"}`),  // the thread's, by its name
			call(toolChangeStyle, `{"instruction":"c","sheet":" Winterstil "}`),    // a kept one, by its whole name
			call(toolChangeStyle, `{"instruction":"d","sheet":"Dudelsack"}`),
			call(toolChangeStyle, `{"instruction":"e","sheet":"Chur Blues"}`),
			call(toolChangeStyle, `{"instruction":"f"}`),
		)),
		fixed(says("Gemacht.")),
	))
	summer, winter := e.keptSheet("Mein Sommerstil"), e.keptSheet("Winterstil")
	e.keptSheet("Dudelsack-Folk")
	// A song's words alone are nothing to write a sound from.
	if _, err := e.st.AddSheet(t.Context(), store.Sheet{Kind: store.SheetSong, Name: "Chur Blues", Lyrics: "[Verse]\nla"}); err != nil {
		t.Fatal(err)
	}
	s, _, _ := e.written()
	e.say(s.ID, "probier ein paar Stile")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user sheet style style style style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	here := th.Sheets[0]
	var got []string
	for _, st := range e.studio.styles {
		if st.Sheet == nil {
			got = append(got, "")
			continue
		}
		got = append(got, st.Sheet.ID)
	}
	if want := []string{summer.ID, here.ID, winter.ID, ""}; !slices.Equal(got, want) {
		t.Errorf("sheets passed to the studio %q, want %q", got, want)
	}
	var stored []string
	for _, st := range th.Styles[1:] {
		stored = append(stored, st.SheetID)
	}
	if want := []string{summer.ID, here.ID, winter.ID, ""}; !slices.Equal(stored, want) {
		t.Errorf("sheets the styles name %q, want %q", stored, want)
	}
	res := toolResults(e.llm.requests()[2])
	if len(res) != 7 {
		t.Fatalf("results %q", res)
	}
	// Only the whole name finds a reference; the refusal names what there is, each once.
	if r := res[4]; !strings.HasPrefix(r, `NOT DONE: there is no style sheet "Dudelsack"`) || !strings.Contains(r, `"Sommer in Chur" (sheet id `+here.ID+`)`) ||
		!strings.Contains(r, `"Mein Sommerstil" (kept)`) || strings.Contains(r, `"Sommer in Chur" (kept)`) || strings.Contains(r, "Chur Blues") ||
		!strings.Contains(r, toolLookUpStyle) {
		t.Errorf("refusal %q", r)
	}
	if r := res[5]; !strings.HasPrefix(r, `NOT DONE: there is no style sheet "Chur Blues"`) {
		t.Errorf("a reference with words only was taken for a sound: %q", r)
	}
	if strings.Contains(res[6], "style sheet") {
		t.Errorf("a change without a sheet speaks of one: %q", res[6])
	}
}
