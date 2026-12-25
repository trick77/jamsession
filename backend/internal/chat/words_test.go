package chat

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

const aSong = "Nachtzug nach Chur by Die Gleisarbeiter"

func lyricLookUp(query string) *llmwire.ChatResponse {
	return does(call(toolLookUpLyrics, `{"query":"`+query+`"}`))
}

// The words of a song that exists are looked up on the web once, kept on its reference, and become the text of a
// song that had none.
func TestLookUpLyrics(t *testing.T) {
	e := newFullEnv(t, script(lyricLookUp(aSong), says("Der Text ist da."), lyricLookUp("nachtzug nach chur by die gleisarbeiter"), says("Der Text ist da.")))
	e.fetch.fail = map[string]bool{"https://example.org/2": true}
	e.studio.wordsTitle = "Nachtzug nach Chur"
	s := e.song()
	e.say(s.ID, "Nimm den Text von Nachtzug nach Chur von den Gleisarbeitern")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user lyrics assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if got := e.search.asked(); !slices.Equal(got, []string{aSong + wordsSuffix}) {
		t.Errorf("searches %q", got)
	}
	// The first pages are read in full until three could be; one that cannot be read is passed over.
	if got, want := e.fetch.fetched(), []string{"https://example.org/1", "https://example.org/2", "https://example.org/3", "https://example.org/4"}; !slices.Equal(got, want) {
		t.Errorf("pages read %q, want %q", got, want)
	}
	asked := e.studio.wordsRequests()
	if len(asked) != 1 || asked[0].SongID != s.ID || asked[0].Query != aSong || len(asked[0].Pages) != wordsRead ||
		asked[0].Pages[0].Content != "<https://example.org/1>" || asked[0].Pages[1].URL != "https://example.org/3" {
		t.Fatalf("words requests %+v", asked)
	}
	if len(th.Lyrics) != 1 || th.Lyrics[0].Body != theWords || th.Lyrics[0].Language != "de" || th.Song.LyricsID != th.Lyrics[0].ID {
		t.Errorf("lyrics %+v, song %+v, want the words as the text that counts", th.Lyrics, th.Song)
	}
	// Until it gets a name of its own, the song goes under the one its words are from.
	if th.Song.Title != "Nachtzug nach Chur" {
		t.Errorf("title %q, want the name of the song the words are from", th.Song.Title)
	}
	all, err := e.st.Sheets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Kind != store.SheetSong || all[0].Name != aSong || all[0].Lyrics != theWords || all[0].LyricsLanguage != "de" ||
		all[0].LyricsSource != "https://example.org/1" || all[0].Traits != "" || all[0].SongID != s.ID {
		t.Fatalf("references %+v, want the song with its words and nothing about its sound", all)
	}
	// A song with words and no sound is told to get one; nothing is recorded.
	if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "are on a card and count") ||
		!strings.Contains(res[0], "has no style yet: call "+toolChangeStyle) {
		t.Errorf("result %q", res)
	}
	if got := e.rec.recordings(); len(got) != 0 {
		t.Errorf("recordings %+v, want none", got)
	}
	// A reference with words only is no style sheet: the model is not shown it as one.
	last := e.llm.requests()[1]
	if msg := last.Messages[0].Text + last.Messages[len(last.Messages)-1].Text; strings.Contains(msg, "Style sheets kept") {
		t.Errorf("the words-only reference is listed as a style sheet")
	}

	// Asked again, in another song and another spelling: the kept words, and the web is left alone.
	second, _, _ := e.written()
	e.say(second.ID, "nochmal den Text vom Nachtzug")
	th = e.answered(second.ID, store.ItemAssistant, 1)
	if len(e.search.asked()) != 1 || len(e.studio.wordsRequests()) != 1 {
		t.Errorf("searched %d times, asked the studio %d times, want once each", len(e.search.asked()), len(e.studio.wordsRequests()))
	}
	// This song has a text that counts: the words are a version to take over.
	if len(th.Lyrics) != 2 || th.Lyrics[1].Body != theWords || th.Song.LyricsID != th.Lyrics[0].ID {
		t.Errorf("lyrics %+v, song %+v, want the words as a second version that does not count", th.Lyrics, th.Song)
	}
	if res := toolResults(e.llm.requests()[3]); len(res) != 1 || !strings.Contains(res[0], "does NOT count yet") || !strings.Contains(res[0], `base "latest"`) {
		t.Errorf("result %q", res)
	}
}

// The words go onto the reference the song already has for its sound, and a sound asked for later onto the
// reference that has the words.
func TestLookUpLyrics_oneReferencePerSong(t *testing.T) {
	t.Run("the sound was there first", func(t *testing.T) {
		e := newFullEnv(t, script(lyricLookUp("Nachtzug nach Chur"), says("Da.")))
		e.studio.wordsName = aSong
		kept, err := e.st.AddSheet(t.Context(), store.Sheet{Kind: store.SheetSong, Name: aSong, Summary: "Calm.", Traits: theTraits, Known: true})
		if err != nil {
			t.Fatal(err)
		}
		s := e.song()
		e.say(s.ID, "nimm den Text vom Nachtzug")
		e.answered(s.ID, store.ItemAssistant, 1)
		all, _ := e.st.Sheets(t.Context())
		if len(all) != 1 || all[0].ID != kept.ID || all[0].Lyrics != theWords || all[0].Traits != theTraits ||
			!slices.Equal(all[0].Aliases, []string{"nachtzug nach chur"}) {
			t.Fatalf("references %+v, want the one, with sound and words, found by the wording asked for", all)
		}
	})

	t.Run("the words were there first", func(t *testing.T) {
		e := newFullEnv(t, script(lyricLookUp(aSong), says("Da."),
			does(call(toolLookUpStyle, `{"query":"`+aSong+`","song":true}`)), says("Da.")))
		e.studio.sheet = func(sh *studio.Sheet) { sh.Kind = store.SheetSong }
		s := e.song()
		for i := range 2 {
			e.say(s.ID, "Nachtzug")
			e.answered(s.ID, store.ItemAssistant, i+1)
		}
		all, _ := e.st.Sheets(t.Context())
		if len(all) != 1 || all[0].Lyrics != theWords || all[0].Traits != theTraits || !all[0].Known {
			t.Fatalf("references %+v, want the one, with words and sound", all)
		}
	})

	// Whatever either side takes the thing for, one name has one reference: a second under the same key would
	// hide the first one's half.
	t.Run("the words were there first, the sound asked for as no song", func(t *testing.T) {
		e := newFullEnv(t, script(lyricLookUp(aSong), says("Da."),
			does(call(toolLookUpStyle, `{"query":"`+aSong+`"}`)), says("Da.")))
		e.studio.sheet = func(sh *studio.Sheet) { sh.Kind, sh.Name = store.SheetSong, aSong }
		s := e.song()
		for i := range 2 {
			e.say(s.ID, "Nachtzug")
			e.answered(s.ID, store.ItemAssistant, i+1)
		}
		all, _ := e.st.Sheets(t.Context())
		if len(all) != 1 || all[0].Lyrics != theWords || all[0].Traits != theTraits {
			t.Fatalf("references %+v, want the one, with words and sound", all)
		}
	})

	t.Run("a guess under the song's name was there first", func(t *testing.T) {
		e := newFullEnv(t, script(lyricLookUp(aSong), says("Da.")))
		kept, err := e.st.AddSheet(t.Context(), store.Sheet{Kind: store.SheetGenre, Name: aSong, Summary: "Vague.", Traits: theTraits})
		if err != nil {
			t.Fatal(err)
		}
		s := e.song()
		e.say(s.ID, "nimm den Text vom Nachtzug")
		e.answered(s.ID, store.ItemAssistant, 1)
		all, _ := e.st.Sheets(t.Context())
		if len(all) != 1 || all[0].ID != kept.ID || all[0].Kind != store.SheetSong || all[0].Lyrics != theWords || all[0].Traits != theTraits {
			t.Fatalf("references %+v, want the one, now a song with its words", all)
		}
	})

	// The artist's reference is no place for one song's words.
	t.Run("not onto the artist", func(t *testing.T) {
		e := newFullEnv(t, script(lyricLookUp("Die Gleisarbeiter"), says("Da.")))
		if _, err := e.st.AddSheet(t.Context(), store.Sheet{Kind: store.SheetArtist, Name: "Die Gleisarbeiter", Summary: "Calm.", Traits: theTraits}); err != nil {
			t.Fatal(err)
		}
		e.studio.wordsName = aSong
		s := e.song()
		e.say(s.ID, "nimm den Text")
		e.answered(s.ID, store.ItemAssistant, 1)
		all, _ := e.st.Sheets(t.Context())
		if len(all) != 2 {
			t.Fatalf("references %+v, want the artist and the song", all)
		}
		for _, sh := range all {
			if (sh.Kind == store.SheetArtist) == (sh.Lyrics != "") {
				t.Errorf("reference %q of kind %q has words %q", sh.Name, sh.Kind, sh.Lyrics)
			}
			// The artist's name keeps leading to the artist alone.
			if sh.Kind == store.SheetSong && len(sh.Aliases) != 0 {
				t.Errorf("the song is also found as %q", sh.Aliases)
			}
		}
	})
}

// Kept words come without the song's own name: a reference's name ("Stand by Me by Ben E. King") cannot be taken
// apart again. A new song that begins with them has the model set its title.
func TestLookUpLyrics_keptWordsLeaveTheTitleToTheModel(t *testing.T) {
	e := newFullEnv(t, script(lyricLookUp("Stand by Me"), says("Da.")))
	if _, err := e.st.AddSheet(t.Context(), store.Sheet{Kind: store.SheetSong, Name: "Stand by Me", Lyrics: theWords, LyricsLanguage: "en"}); err != nil {
		t.Fatal(err)
	}
	s := e.song()
	e.say(s.ID, "take the lyrics of Stand by Me")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if th.Song.Title != "" {
		t.Errorf("title %q, want none guessed from the reference's name", th.Song.Title)
	}
	if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "has no title yet: call "+toolSetTitle) {
		t.Errorf("result %q", res)
	}
	if len(e.search.asked()) != 0 {
		t.Errorf("kept words were searched again")
	}
}

// A song with looked-up words and no style that is written after all: the style counts, the new text waits, and
// the model is told which is which.
func TestWriteSong_afterWordsThatExist(t *testing.T) {
	e := newFullEnv(t, script(lyricLookUp(aSong), says("Da."), does(call(toolWriteSong, `{"idea":"als langsame Ballade"}`)), says("Da.")))
	s := e.song()
	for i := range 2 {
		e.say(s.ID, "Nachtzug")
		e.answered(s.ID, store.ItemAssistant, i+1)
	}
	th, err := e.st.Thread(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(th.Lyrics) != 2 || th.Song.LyricsID != th.Lyrics[0].ID || len(th.Styles) != 1 || th.Song.StyleID != th.Styles[0].ID {
		t.Fatalf("song %+v, want the looked-up words and the new style to count", th.Song)
	}
	res := toolResults(e.llm.requests()[3])
	if len(res) != 1 || !strings.Contains(res[0], "The new style is on a card and counts") || !strings.Contains(res[0], "The new text is on a card too. It does NOT count yet") {
		t.Errorf("result %q", res)
	}
	if got := e.rec.recordings(); len(got) != 0 {
		t.Errorf("recordings %+v, want none", got)
	}
}

// Words too long for one recording are shown and kept, but do not become the text that counts: beside them no
// style could be written and nothing recorded.
func TestLookUpLyrics_tooLongToRecord(t *testing.T) {
	e := newFullEnv(t, script(lyricLookUp(aSong), says("Der Text ist zu lang.")))
	e.studio.wordsBody = "[Verse 1]\n" + strings.Repeat("la la la la\n", 400)
	s := e.song()
	e.say(s.ID, "Nimm den Text vom Nachtzug")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user lyrics assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if len(th.Lyrics) != 1 || th.Song.LyricsID != "" {
		t.Errorf("lyrics %d, song %+v, want the words on a card and not counting", len(th.Lyrics), th.Song)
	}
	if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "too long to be recorded") ||
		!strings.Contains(res[0], "do NOT count") || !strings.Contains(res[0], toolChangeLyrics) {
		t.Errorf("result %q", res)
	}
	if all, _ := e.st.Sheets(t.Context()); len(all) != 1 || all[0].Lyrics == "" {
		t.Errorf("references %d, want the words kept all the same", len(all))
	}
}

// After the words of a song that exists, a model for the sound leads to a style for them, not to a new song.
func TestLookUpStyle_afterWordsThatExist(t *testing.T) {
	e := newFullEnv(t, script(
		does(call(toolLookUpLyrics, `{"query":"`+aSong+`"}`), call(toolLookUpStyle, `{"query":"Die Wartenden"}`)),
		says("Da."),
	))
	s := e.song()
	e.say(s.ID, "Nimm den Text vom Nachtzug, klingt wie Die Wartenden")
	e.answered(s.ID, store.ItemAssistant, 1)
	res := toolResults(e.llm.requests()[1])
	if len(res) != 2 || !strings.Contains(res[1], "now call "+toolChangeStyle+" with sheet") || strings.Contains(res[1], toolWriteSong) {
		t.Errorf("results %q, want the look-up to lead to %s", res, toolChangeStyle)
	}
}

func TestLookUpLyrics_notToBeHad(t *testing.T) {
	for name, tc := range map[string]struct {
		search   *fakeSearcher
		allFail  bool
		wordsErr error
		want     string
	}{
		"no web":              {nil, false, nil, "cannot be looked up here"},
		"search fails":        {&fakeSearcher{err: errors.New("quota")}, false, nil, "were not found on the web"},
		"nothing found":       {&fakeSearcher{}, false, nil, "were not found on the web"},
		"no page can be read": {&fakeSearcher{found: newFullEnv(t, script()).search.found}, true, nil, "were not found on the web"},
		"no page holds them":  {&fakeSearcher{found: newFullEnv(t, script()).search.found}, false, studio.ErrNoWords, "were not found on the web"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnvWith(t, script(does(call(toolLookUpLyrics, `{"query":"Nachtzug"}`), call(toolLookUpLyrics, `{"query":" "}`)), says("Den Text finde ich nicht.")), nil, tc.search)
			e.studio.wordsErr = tc.wordsErr
			if tc.allFail {
				e.fetch.fail = map[string]bool{}
				for _, r := range tc.search.found {
					e.fetch.fail[r.URL] = true
				}
			}
			s := e.song()
			e.say(s.ID, "nimm den Text vom Nachtzug")
			th := e.answered(s.ID, store.ItemAssistant, 1)
			if got, want := kinds(th), "user assistant"; got != want {
				t.Fatalf("thread %q, want %q", got, want)
			}
			res := toolResults(e.llm.requests()[1])
			if len(res) != 2 || !strings.HasPrefix(res[0], "NOT DONE") || !strings.Contains(res[0], tc.want) || !strings.Contains(res[1], "NOT DONE: no song named") {
				t.Errorf("results %q, want a refusal that says %q", res, tc.want)
			}
			if all, _ := e.st.Sheets(t.Context()); len(all) != 0 || len(th.Lyrics) != 0 {
				t.Errorf("something was kept: %+v, %+v", all, th.Lyrics)
			}
		})
	}

	t.Run("the studio fails", func(t *testing.T) {
		e := newFullEnv(t, script(lyricLookUp("Nachtzug")))
		e.studio.wordsErr = errors.New("upstream down")
		s := e.song()
		e.say(s.ID, "nimm den Text vom Nachtzug")
		th := e.answered(s.ID, store.ItemNote, 1)
		if got, want := kinds(th), "user note"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
	})
}

// A song that has words and no sound gets its first style from change_style.
func TestChangeStyle_firstStyleForWordsThatExist(t *testing.T) {
	e := newFullEnv(t, script(
		does(call(toolLookUpLyrics, `{"query":"`+aSong+`"}`), call(toolChangeStyle, `{"instruction":"als ruhige Ballade"}`)),
		says("Text und Stil sind da."),
	))
	s := e.song()
	e.say(s.ID, "Nachtzug nach Chur von den Gleisarbeitern als ruhige Ballade")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user lyrics style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	// Begun with the words of a song that exists, the song is not written over them.
	if len(e.studio.drafts) != 0 {
		t.Errorf("a song was drafted: %+v", e.studio.drafts)
	}
	if len(e.studio.styles) != 1 || e.studio.styles[0].Style.Caption != "" || e.studio.styles[0].Lyrics != theWords ||
		e.studio.styles[0].Instruction != "als ruhige Ballade" {
		t.Fatalf("style requests %+v, want one from no style, with the words", e.studio.styles)
	}
	if len(th.Styles) != 1 || th.Song.StyleID != th.Styles[0].ID {
		t.Errorf("styles %+v, song %+v, want the first style to count", th.Styles, th.Song)
	}
	if res := toolResults(e.llm.requests()[1]); len(res) != 2 || !strings.Contains(res[1], "is on a card and counts") {
		t.Errorf("results %q", res)
	}
}
