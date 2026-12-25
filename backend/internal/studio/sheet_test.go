package studio

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

const goodTraits = "Slow folk rock from the late seventies, swaying tempo, fingerpicked steel-string guitar and brushed drums, " +
	"hushed male baritone close to the microphone, dry and warm production, long instrumental intro, builds to a full last chorus"

var pages = []api.SearchResult{
	{Title: "  Wie der Nachtzug\nklingt ", URL: "https://example.org/nachtzug", Content: "Langsamer Folkrock mit gezupfter Gitarre."},
	{Title: "Die Gleisarbeiter", URL: "https://example.org/band/", Content: "Die Band spielt seit 1978."},
	{Title: "Songtext", URL: "https://example.org/lyrics", Content: strings.Repeat("la ", 2000)},
	{Title: "Doppelt", URL: "https://example.org/nachtzug/", Content: "dieselbe Seite noch einmal"},
	{Title: "", URL: "https://example.org/leer", Content: " "},
	{Title: "Ohne Adresse", URL: " ", Content: "nichts"},
}

func sheetAnswer(t *testing.T, over map[string]any) string {
	fields := map[string]any{
		"kind":    "song",
		"name":    "Nachtzug nach Chur von den Gleisarbeitern",
		"names":   []string{"Die Gleisarbeiter", "Nachtzug nach Chur"},
		"known":   true,
		"summary": "A slow song with a  warm male voice.\nIt sounds wide open.",
		"traits":  goodTraits,
		"sources": []string{},
	}
	for k, v := range over {
		fields[k] = v
	}
	return answer(t, fields)
}

func TestStyleSheet(t *testing.T) {
	s, llm, runs := newStudio(sheetAnswer(t, map[string]any{
		"name": ` "Nachtzug nach Chur von den Gleisarbeitern" `,
		"sources": []string{
			"https://example.org/band", // without the slash the search gave it
			"https://example.org/made-up",
			"https://example.org/nachtzug",
			"https://example.org/nachtzug/",
			"https://example.org/lyrics",
		},
	}))
	sh, err := s.StyleSheet(t.Context(), SheetRequest{SongID: "song1", Query: "  Nachtzug nach Chur   Gleisarbeiter ", Results: pages})
	if err != nil {
		t.Fatal(err)
	}
	if sh.Name != "Nachtzug nach Chur von den Gleisarbeitern" {
		t.Errorf("name %q", sh.Name)
	}
	if want := "A slow song with a warm male voice. It sounds wide open."; sh.Summary != want {
		t.Errorf("summary %q, want %q", sh.Summary, want)
	}
	if sh.Kind != store.SheetSong || !sh.Known {
		t.Errorf("kind %q, known %v, want a song the model knows", sh.Kind, sh.Known)
	}
	if sh.Traits != goodTraits {
		t.Errorf("traits %q", sh.Traits)
	}
	// Only pages that were given, each once, under the title and address the search gave them.
	want := []store.Source{
		{Title: "Die Gleisarbeiter", URL: "https://example.org/band/"},
		{Title: "Wie der Nachtzug klingt", URL: "https://example.org/nachtzug"},
		{Title: "Songtext", URL: "https://example.org/lyrics"},
	}
	if !slices.Equal(sh.Sources, want) {
		t.Errorf("sources %+v\nwant    %+v", sh.Sources, want)
	}

	user := llm.lastUser(0)
	for _, w := range []string{
		"Named as the model for the sound: Nachtzug nach Chur Gleisarbeiter",
		"address: https://example.org/nachtzug\ntitle: Wie der Nachtzug klingt\nLangsamer Folkrock",
		"address: https://example.org/band/",
	} {
		if !strings.Contains(user, w) {
			t.Errorf("request lacks %q:\n%s", w, user)
		}
	}
	if n := strings.Count(user, "<page>"); n != 3 {
		t.Errorf("%d pages in the request, want the 3 with an address and something to read, each once", n)
	}
	if n := utf8.RuneCountInString(user); n > 3*pageChars {
		t.Errorf("the request has %d characters: a long page was not cut", n)
	}
	if len(runs.runs) != 1 || runs.runs[0].Prompt != PromptSheet || runs.runs[0].SongID != "song1" || runs.runs[0].Role != RoleWrite {
		t.Errorf("runs %+v", runs.runs)
	}

	if _, err := s.StyleSheet(t.Context(), SheetRequest{Query: " "}); err == nil {
		t.Error("an empty query was accepted")
	}
	if llm.calls() != 1 {
		t.Errorf("calls %d, want 1", llm.calls())
	}
}

func TestStyleSheet_sourcesAreCapped(t *testing.T) {
	var many []api.SearchResult
	var urls []string
	for i := range 7 {
		u := fmt.Sprintf("https://example.org/%d", i)
		many = append(many, api.SearchResult{Title: fmt.Sprint("Seite ", i), URL: u, Content: "x"})
		urls = append(urls, u)
	}
	s, _, _ := newStudio(sheetAnswer(t, map[string]any{"sources": urls}))
	sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Die Gleisarbeiter", Results: many})
	if err != nil {
		t.Fatal(err)
	}
	if len(sh.Sources) != 4 || sh.Sources[3].URL != "https://example.org/3" {
		t.Errorf("sources %+v, want the first four", sh.Sources)
	}
}

func TestStyleSheet_withoutPages(t *testing.T) {
	s, llm, _ := newStudio(sheetAnswer(t, map[string]any{
		"name":    "",
		"sources": []string{"https://example.org/nachtzug", "https://de.wikipedia.org/wiki/Nachtzug"},
	}))
	sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Nachtzug nach Chur"})
	if err != nil {
		t.Fatal(err)
	}
	// Written from what the model knows: whatever addresses it lists, none was given to it.
	if sh.Sources == nil || len(sh.Sources) != 0 {
		t.Errorf("sources %+v, want none", sh.Sources)
	}
	if sh.Name != "Nachtzug nach Chur" {
		t.Errorf("name %q, want the query where the model gave none", sh.Name)
	}
	if user := llm.lastUser(0); !strings.Contains(user, "Pages: none.") || strings.Contains(user, "<page>") {
		t.Errorf("request:\n%s", user)
	}
}

// The query comes back with its capitals put right; other words than were asked are not what was asked.
func TestStyleSheet_asked(t *testing.T) {
	for asked, want := range map[string]string{
		"Toten Hosen":     "Toten Hosen",
		"Die Toten Hosen": "toten hosen",
		"":                "toten hosen",
	} {
		s, _, _ := newStudio(sheetAnswer(t, map[string]any{"kind": "artist", "name": "", "asked": asked}))
		sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "toten hosen"})
		if err != nil {
			t.Fatal(err)
		}
		if sh.Asked != want || sh.Name != want {
			t.Errorf("asked %q: %q, name %q, want %q", asked, sh.Asked, sh.Name, want)
		}
	}
}

// What the sheet describes and how well the model knows it is the model's to say; a model that does not say how
// well counts as guessing, and a kind there is none of is no kind.
func TestStyleSheet_kindAndKnown(t *testing.T) {
	for name, tc := range map[string]struct {
		over      map[string]any
		wantKind  string
		wantKnown bool
	}{
		"a song it does not know, described as its artist": {map[string]any{"kind": " Artist ", "name": "Die Gleisarbeiter"}, store.SheetArtist, true},
		"a guess":           {map[string]any{"kind": "genre", "names": []string{}, "known": false}, store.SheetGenre, false},
		"known left out":    {map[string]any{"known": nil}, store.SheetSong, false},
		"a kind of its own": {map[string]any{"kind": "album"}, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := newStudio(sheetAnswer(t, tc.over))
			sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Nachtzug nach Chur"})
			if err != nil {
				t.Fatal(err)
			}
			if sh.Kind != tc.wantKind || sh.Known != tc.wantKnown {
				t.Errorf("kind %q, known %v, want %q, %v", sh.Kind, sh.Known, tc.wantKind, tc.wantKnown)
			}
		})
	}
}

func TestStyleSheet_traitsNeverNameAnyone(t *testing.T) {
	named := "Slow folk rock in the manner of Die Gleisarbeiter, swaying tempo, brushed drums. Hushed baritone, like on Nachtzug nach Chur. " +
		"Dry and warm production, long instrumental intro"

	t.Run("sent back, then clean", func(t *testing.T) {
		s, llm, _ := newStudio(sheetAnswer(t, map[string]any{"traits": named}), sheetAnswer(t, nil))
		sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Nachtzug nach Chur Gleisarbeiter"})
		if err != nil {
			t.Fatal(err)
		}
		if llm.calls() != 2 {
			t.Fatalf("calls %d, want 2", llm.calls())
		}
		if back := llm.lastUser(1); !strings.Contains(back, "nachtzug nach chur") || !strings.Contains(back, "gleisarbeiter") ||
			!strings.Contains(back, "must not carry any artist, band, song or album name") {
			t.Errorf("the model was not told which names to leave out: %s", back)
		}
		if sh.Traits != goodTraits {
			t.Errorf("traits %q", sh.Traits)
		}
	})

	t.Run("named twice: the phrases go", func(t *testing.T) {
		s, _, _ := newStudio(sheetAnswer(t, map[string]any{"traits": named}), sheetAnswer(t, map[string]any{"traits": named}))
		sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Nachtzug nach Chur Gleisarbeiter"})
		if err != nil {
			t.Fatal(err)
		}
		want := "swaying tempo, brushed drums. Hushed baritone. Dry and warm production, long instrumental intro"
		if sh.Traits != want {
			t.Errorf("traits %q\nwant   %q", sh.Traits, want)
		}
	})

	t.Run("a name of ordinary words, twice: cut whole, its words stay", func(t *testing.T) {
		traits := "Lush seventies pop rock, electric guitar, orchestra strings, light touch on the drums, " +
			"strings as the Electric Light Orchestra used them, stacked falsetto harmonies"
		over := map[string]any{"kind": "artist", "name": "Electric Light Orchestra", "names": []string{"Electric Light Orchestra"}, "traits": traits}
		s, _, _ := newStudio(sheetAnswer(t, over), sheetAnswer(t, over))
		sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Electric Light Orchestra"})
		if err != nil {
			t.Fatal(err)
		}
		want := "Lush seventies pop rock, electric guitar, orchestra strings, light touch on the drums, stacked falsetto harmonies"
		if sh.Traits != want {
			t.Errorf("traits %q\nwant   %q", sh.Traits, want)
		}
	})

	t.Run("nothing left", func(t *testing.T) {
		only := "Sounds like the Gleisarbeiter, like Nachtzug nach Chur"
		s, _, _ := newStudio(sheetAnswer(t, map[string]any{"traits": only}), sheetAnswer(t, map[string]any{"traits": only}))
		if _, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Gleisarbeiter"}); err == nil {
			t.Error("traits of names only were accepted")
		}
	})

	for name, tc := range map[string]struct {
		query  string
		over   map[string]any
		caught string // "" when the traits are fine as they are
	}{
		// The query is a name even where the model lists none.
		"the query": {
			query:  "Gleisarbeiter",
			over:   map[string]any{"kind": "artist", "name": "Die Gleisarbeiter", "names": []string{}, "traits": goodTraits + ", the Gleisarbeiter's trademark"},
			caught: "gleisarbeiter",
		},
		// A name the model corrected is caught in the spelling it gave.
		"the name": {
			query:  "Gleisarbeitr",
			over:   map[string]any{"kind": "artist", "name": "Die Gleisarbeiter", "names": []string{}, "traits": goodTraits + ", Die Gleisarbeiter harmonies"},
			caught: "die gleisarbeiter",
		},
		// An act called by music words leaves those words to the traits: only the whole name is one.
		"the words of a name are no names": {
			query: "Electric Light Orchestra",
			over: map[string]any{"kind": "artist", "name": "Electric Light Orchestra", "names": []string{"Electric Light Orchestra", "Jeff Lynne"},
				"traits": "Lush seventies pop rock, electric guitar, orchestra strings, light touch on the drums, stacked falsetto harmonies"},
		},
		"the whole name still is one": {
			query: "Electric Light Orchestra",
			over: map[string]any{"kind": "artist", "name": "Electric Light Orchestra", "names": []string{},
				"traits": goodTraits + ", strings as the Electric Light Orchestra used them"},
			caught: "electric light orchestra",
		},
		"two words, both ordinary": {
			query: "Deep Purple",
			over: map[string]any{"kind": "artist", "name": "Deep Purple", "names": []string{"Deep Purple"},
				"traits": "Heavy early-seventies hard rock, deep distorted organ, galloping drums, high wailing tenor, purple-hued psychedelic haze"},
		},
		"a one-word name, as that word": {
			query:  "Queen",
			over:   map[string]any{"kind": "artist", "name": "Queen", "names": []string{"Queen"}, "traits": goodTraits + ", Queen harmonies"},
			caught: "queen",
		},
		"a one-word name is not found in another word": {
			query: "Queen",
			over:  map[string]any{"kind": "artist", "name": "Queen", "names": []string{"Queen"}, "traits": goodTraits + ", sung by drag queens in a choir"},
		},
		"a listed name the query does not hold": {
			query:  "Nachtzug nach Chur",
			over:   map[string]any{"names": []string{"Hans Muster"}, "traits": goodTraits + ", produced by Hans Muster"},
			caught: "hans muster",
		},
		"a short name, whole": {
			query:  "Uz",
			over:   map[string]any{"kind": "artist", "name": "Uz", "names": []string{"Uz"}, "traits": goodTraits + ", as Uz would"},
			caught: "uz",
		},
		// A genre's name is what the traits have to say.
		"a genre names itself": {
			query: "Synthwave",
			over:  map[string]any{"kind": "genre", "name": "Synthwave", "names": []string{}, "traits": "Synthwave of the eighties revival, steady drum machine, wide analog pads, gated snare, glossy production"},
		},
		"a genre, but a band named in it": {
			query:  "Synthwave",
			over:   map[string]any{"kind": "genre", "name": "Synthwave", "names": []string{"Die Gleisarbeiter"}, "traits": "Synthwave like Die Gleisarbeiter, steady drum machine, wide analog pads"},
			caught: "die gleisarbeiter",
		},
		// Small words of a title are no names: "nach" and "von" stay usable, and so does a word inside another.
		"stop words and parts of words": {
			query: "Nachtzug nach Chur von den Gleisarbeitern",
			over:  map[string]any{"traits": goodTraits + ", church organ pads, vonnegut-dry humour nach und nach"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, llm, _ := newStudio(sheetAnswer(t, tc.over), sheetAnswer(t, map[string]any{"kind": "genre", "names": []string{}}))
			sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: tc.query})
			if err != nil {
				t.Fatal(err)
			}
			if tc.caught == "" {
				if llm.calls() != 1 || sh.Traits != tc.over["traits"] {
					t.Errorf("calls %d, traits %q: sent back without a name in them", llm.calls(), sh.Traits)
				}
				return
			}
			if llm.calls() != 2 {
				t.Fatalf("calls %d, want the answer sent back", llm.calls())
			}
			if back := llm.lastUser(1); !strings.Contains(back, "the traits name "+tc.caught) {
				t.Errorf("the model was told %q, want it to name %q", back, tc.caught)
			}
		})
	}
}

func TestStyleSheet_missingParts(t *testing.T) {
	for name, over := range map[string]map[string]any{
		"no summary": {"summary": " "},
		"no traits":  {"traits": "rock"},
	} {
		s, llm, _ := newStudio(sheetAnswer(t, over), sheetAnswer(t, over))
		if _, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Gleisarbeiter"}); err == nil {
			t.Errorf("%s: no error", name)
		}
		if llm.calls() != 2 {
			t.Errorf("%s: calls %d, want 2", name, llm.calls())
		}
	}
	// Traits that run on are cut at a phrase, not refused.
	long := goodTraits + strings.Repeat(", warm analog tape saturation", 60)
	s, _, _ := newStudio(sheetAnswer(t, map[string]any{"traits": long}))
	sh, err := s.StyleSheet(t.Context(), SheetRequest{Query: "Gleisarbeiter"})
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(sh.Traits); n > traitsMax || !strings.HasSuffix(sh.Traits, "saturation") {
		t.Errorf("traits have %d characters and end %q", n, sh.Traits[len(sh.Traits)-20:])
	}
}

func TestStylesFromASheet(t *testing.T) {
	sheet := &store.Sheet{ID: "sheet1", Name: "Nachtzug nach Chur von den Gleisarbeitern", Summary: "Klingt weit.", Traits: goodTraits}

	t.Run("draft", func(t *testing.T) {
		s, llm, _ := newStudio(draftAnswer(t, nil))
		d, err := s.Draft(t.Context(), DraftRequest{
			Idea: "ein Lied übers Heimkommen", Sheet: sheet,
			ArtistSound: "Rauer Gesang, viel Gitarre.", ArtistVoice: "Erzählt in der Ich-Form.", ArtistProven: "Refrain mit Chor",
		})
		if err != nil {
			t.Fatal(err)
		}
		if d.Style.SheetID != "sheet1" {
			t.Errorf("style %+v, want it to name the sheet", d.Style)
		}
		user := llm.lastUser(0)
		for _, w := range []string{
			"Reference for the sound:\n" + goodTraits, "How the artist's music usually sounds: Rauer Gesang, viel Gitarre.",
			"How the artist's lyrics speak: Erzählt in der Ich-Form.", "What has worked for the artist before: Refrain mit Chor",
			"Idea: ein Lied übers Heimkommen",
		} {
			if !strings.Contains(user, w) {
				t.Errorf("request lacks %q:\n%s", w, user)
			}
		}
		// The writer of the caption never learns whose sound it is.
		if strings.Contains(user, "Gleisarbeiter") || strings.Contains(user, "Klingt weit") {
			t.Errorf("the sheet's name or summary reached the writer:\n%s", user)
		}
	})

	t.Run("change", func(t *testing.T) {
		s, llm, _ := newStudio(draftAnswer(t, nil), draftAnswer(t, nil))
		cur := store.Style{Summary: "eher schnell", Caption: goodCaption, SheetID: "older"}
		st, err := s.ChangeStyle(t.Context(), StyleRequest{Style: cur, Sheet: sheet, ArtistSound: "Rauer Gesang."})
		if err != nil {
			t.Fatal(err)
		}
		if st.SheetID != "sheet1" || st.Caption != goodCaption {
			t.Errorf("style %+v", st)
		}
		user := llm.lastUser(0)
		for _, w := range []string{"Reference for the sound:\n" + goodTraits, "How the artist's music usually sounds: Rauer Gesang.", "Instruction: Write the style from the reference."} {
			if !strings.Contains(user, w) {
				t.Errorf("request lacks %q:\n%s", w, user)
			}
		}
		if strings.Contains(user, "Gleisarbeiter") {
			t.Errorf("the sheet's name reached the writer:\n%s", user)
		}

		// A change without a sheet names none, whatever the style it started from was written from.
		st, err = s.ChangeStyle(t.Context(), StyleRequest{Style: cur, Instruction: "langsamer"})
		if err != nil {
			t.Fatal(err)
		}
		if st.SheetID != "" {
			t.Errorf("style names sheet %q", st.SheetID)
		}
		if user := llm.lastUser(1); strings.Contains(user, "Reference for the sound") || strings.Contains(user, "the artist") {
			t.Errorf("a reference or an artist where there is none:\n%s", user)
		}
	})

	t.Run("lyrics keep to the artist's voice", func(t *testing.T) {
		s, llm, _ := newStudio(answer(t, map[string]any{"lyrics": goodLyrics, "language": "de"}))
		if _, err := s.RewriteLyrics(t.Context(), LyricsRequest{Lyrics: goodLyrics, Instruction: "wärmer", ArtistVoice: "Erzählt in der Ich-Form."}); err != nil {
			t.Fatal(err)
		}
		if user := llm.lastUser(0); !strings.Contains(user, "How the artist's lyrics speak: Erzählt in der Ich-Form.") {
			t.Errorf("request:\n%s", user)
		}
	})
}

func TestSuggestNames_album(t *testing.T) {
	s, llm, runs := newStudio(answer(t, map[string]any{"names": []string{"Erste Platte", "Am Gleis", "komm heim", "Spät"}}))
	names, err := s.SuggestNames(t.Context(), NamesRequest{What: NameAlbum, Lyrics: goodLyrics, Taken: []string{"Erste Platte", "Komm heim"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names, "|"); got != "Am Gleis|Spät" {
		t.Errorf("names %q", got)
	}
	if user := llm.lastUser(0); !strings.Contains(user, "What to name: album") || !strings.Contains(user, "- Erste Platte") {
		t.Errorf("request:\n%s", user)
	}
	if runs.runs[0].Prompt != PromptNames {
		t.Errorf("runs %+v", runs.runs)
	}

	// An artist's name that another artist has is never suggested, however it is spelt.
	s, _, _ = newStudio(answer(t, map[string]any{"names": []string{"die pendler", "Die-Pendler", "Gleis Neun"}}))
	names, err = s.SuggestNames(t.Context(), NamesRequest{What: NameArtist, Lyrics: goodLyrics, Taken: []string{"Die Pendler"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names, "|"); got != "Gleis Neun" {
		t.Errorf("names %q", got)
	}
}
