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
	s, _, style := e.written()
	e.say(s.ID, "Mach es im Stil von Nachtzug nach Chur von den Gleisarbeitern")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user sheet style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	// Two searches: how it sounds, and the song itself.
	if got, want := e.search.asked(), []string{query + searchSuffix, query}; !slices.Equal(got, want) {
		t.Errorf("searches %q, want %q", got, want)
	}
	if len(e.studio.sheets) != 1 {
		t.Fatalf("style sheets written %d, want 1", len(e.studio.sheets))
	}
	sr := e.studio.sheets[0]
	if sr.SongID != s.ID || sr.Query != query || len(sr.Results) != 2*perSearch {
		t.Errorf("sheet request: song %q, query %q, %d results; want %d of each search", sr.SongID, sr.Query, len(sr.Results), perSearch)
	}
	if len(th.Sheets) != 1 {
		t.Fatalf("sheets in the thread %d, want 1", len(th.Sheets))
	}
	sheet := th.Sheets[0]
	if sheet.SongID != s.ID || sheet.Name != query || sheet.Summary != "Klingt ruhig und weit." || sheet.Traits != theTraits ||
		len(sheet.Sources) != 2*perSearch || sheet.Sources[0] != (store.Source{Title: "Seite eins", URL: "https://example.org/1"}) || sheet.Saved {
		t.Errorf("stored sheet %+v", sheet)
	}
	if th.Items[1].Ref != sheet.ID {
		t.Errorf("the sheet card shows %q, want %q", th.Items[1].Ref, sheet.ID)
	}

	reqs := e.llm.requests()
	looked := toolResults(reqs[1])
	if len(looked) != 1 || !strings.Contains(looked[0], "(sheet id "+sheet.ID+")") || !strings.Contains(looked[0], sheet.Summary) ||
		!strings.Contains(looked[0], `now call change_style with sheet "`+sheet.ID+`"`) || strings.Contains(looked[0], "generally known") {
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

func TestLookUpStyle_withoutTheWeb(t *testing.T) {
	for name, tc := range map[string]struct {
		search *fakeSearcher
		want   string
	}{
		"no search":      {nil, "The web cannot be searched here"},
		"search fails":   {&fakeSearcher{err: errors.New("quota")}, "The web search did not work"},
		"nothing found":  {&fakeSearcher{}, "The web search found nothing"},
		"an artist only": {&fakeSearcher{found: []api.SearchResult{{Title: "a", URL: "https://example.org/a"}}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnvWith(t, script(does(call(toolLookUpStyle, `{"query":"Die Gleisarbeiter"}`), call(toolLookUpStyle, `{"query":" "}`)), says("Gefunden.")), nil, tc.search)
			s, _, _ := e.written()
			e.say(s.ID, "wie die Gleisarbeiter")

			// A search that cannot be had never fails the turn: the sheet is written without it.
			th := e.answered(s.ID, store.ItemAssistant, 1)
			if got, want := kinds(th), "user sheet assistant"; got != want {
				t.Fatalf("thread %q, want %q", got, want)
			}
			res := toolResults(e.llm.requests()[1])
			if len(res) != 2 || !strings.Contains(res[0], "sheet id "+th.Sheets[0].ID) || !strings.Contains(res[1], "NOT DONE: nothing to look up") {
				t.Fatalf("results %q", res)
			}
			if tc.want == "" {
				if strings.Contains(res[0], "generally known") || len(e.studio.sheets[0].Results) != 1 {
					t.Errorf("result %q, %d results", res[0], len(e.studio.sheets[0].Results))
				}
				// No song was named: one search.
				if got := e.search.asked(); len(got) != 1 {
					t.Errorf("searches %q, want one", got)
				}
				return
			}
			if !strings.Contains(res[0], tc.want) || !strings.Contains(res[0], "generally known") {
				t.Errorf("result %q does not say %q", res[0], tc.want)
			}
			if got := e.studio.sheets[0].Results; len(got) != 0 {
				t.Errorf("results passed on: %+v", got)
			}
			if len(th.Sheets[0].Sources) != 0 {
				t.Errorf("sources %+v", th.Sheets[0].Sources)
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
	if len(th.Sheets) != 0 {
		t.Errorf("a sheet was stored: %+v", th.Sheets)
	}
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
		if got := e.search.asked(); !slices.Equal(got, []string{"Die Gleisarbeiter" + searchSuffix}) {
			t.Errorf("searches %q", got)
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
		if len(e.search.asked()) != 2 || e.studio.drafts[0].Sheet != nil || th.Styles[0].SheetID != "" {
			t.Errorf("searches %q, draft sheet %+v, style %+v", e.search.asked(), e.studio.drafts[0].Sheet, th.Styles[0])
		}
		if res := toolResults(e.llm.requests()[1]); !strings.Contains(res[0], "could NOT be looked up") {
			t.Errorf("result %q", res)
		}
		if len(e.rec.recordings()) != 1 {
			t.Errorf("recordings %d", len(e.rec.recordings()))
		}
	})

	t.Run("a saved sheet needs no look-up", func(t *testing.T) {
		e := newFullEnv(t, script(
			does(call(toolWriteSong, `{"idea":"Heimkommen","sheet":"sommerstil"}`)),
			says("Ich habe den Song geschrieben."),
		))
		saved := e.savedSheet("Mein Sommerstil")
		s := e.song()
		e.say(s.ID, "Ein Lied übers Heimkommen in meinem Sommerstil")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if got, want := kinds(th), "user names lyrics style assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		if len(e.search.asked()) != 0 || len(e.studio.sheets) != 0 {
			t.Errorf("looked up although the sheet is saved: %q", e.search.asked())
		}
		if d := e.studio.drafts[0]; d.Sheet == nil || d.Sheet.ID != saved.ID {
			t.Errorf("draft request sheet %+v", d.Sheet)
		}
		if th.Styles[0].SheetID != saved.ID {
			t.Errorf("style %+v", th.Styles[0])
		}
		// The saved sheets are named to the model, so it can pass one without asking.
		first := e.llm.requests()[0]
		if msg := first.Messages[len(first.Messages)-1].Text; !strings.Contains(msg, `Saved style sheets: "Mein Sommerstil"`) {
			t.Errorf("the model is not shown the saved sheets:\n%s", msg)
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

// savedSheet is a sheet looked up for another song and kept.
func (e *env) savedSheet(name string) store.Sheet {
	e.t.Helper()
	ctx := e.t.Context()
	other := e.song()
	sh, err := e.st.AddSheet(ctx, store.Sheet{SongID: other.ID, Name: name, Summary: "Klingt nach Sommer.", Traits: "Sunny surf pop, jangly guitar"})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.st.SaveSheet(ctx, sh.ID, true); err != nil {
		e.t.Fatal(err)
	}
	return sh
}

func TestSheetResolution(t *testing.T) {
	e := newFullEnv(t, lazy(
		fixed(does(call(toolLookUpStyle, `{"query":"Sommer in Chur"}`))),
		fixed(does(
			call(toolChangeStyle, `{"instruction":"a","sheet":"SOMMERSTIL"}`),   // a saved one, by part of its name
			call(toolChangeStyle, `{"instruction":"b","sheet":"sommer"}`),       // the thread's comes before the saved one
			call(toolChangeStyle, `{"instruction":"c","sheet":" Winterstil "}`), // a saved one, by its whole name
			call(toolChangeStyle, `{"instruction":"d","sheet":"Dudelsack"}`),
			call(toolChangeStyle, `{"instruction":"e"}`),
		)),
		fixed(says("Gemacht.")),
	))
	summer, winter := e.savedSheet("Mein Sommerstil"), e.savedSheet("Winterstil")
	unsaved := e.song()
	if _, err := e.st.AddSheet(t.Context(), store.Sheet{SongID: unsaved.ID, Name: "Dudelsack-Folk", Summary: "x", Traits: "y"}); err != nil {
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
	if len(res) != 6 {
		t.Fatalf("results %q", res)
	}
	// Another song's sheet that nobody saved is none of this song's; the refusal names what there is.
	if r := res[4]; !strings.HasPrefix(r, `NOT DONE: there is no style sheet "Dudelsack"`) || !strings.Contains(r, `"Sommer in Chur" (sheet id `+here.ID+`)`) ||
		!strings.Contains(r, `"Mein Sommerstil" (saved)`) || !strings.Contains(r, toolLookUpStyle) {
		t.Errorf("refusal %q", r)
	}
	if strings.Contains(res[5], "style sheet") {
		t.Errorf("a change without a sheet speaks of one: %q", res[5])
	}
}
