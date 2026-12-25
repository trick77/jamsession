package studio

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/trick77/jamsession/backend/internal/api"
)

var wordPages = []api.SearchResult{
	{Title: "Nachtzug nach Chur Songtext", URL: "https://example.org/words/", Content: "Menu\n\nDer Zug fährt los\n" + strings.Repeat("la la la\n", 3000)},
	{Title: "Die Gleisarbeiter", URL: "https://example.org/band", Content: "Die Band spielt seit 1978."},
	{Title: "", URL: "https://example.org/empty", Content: " "},
	{Title: "Dritte", URL: "https://example.org/3", Content: "x"},
	{Title: "Vierte", URL: "https://example.org/4", Content: "y"},
}

func wordsAnswer(t *testing.T, over map[string]any) string {
	fields := map[string]any{
		"found":    true,
		"name":     ` "Nachtzug nach Chur by Die Gleisarbeiter" `,
		"language": "de-CH",
		"lyrics":   "**Verse 1**\nDer Zug fährt los\nIch weiß nicht wohin\n\n[Chorus]\nNach Chur, nach Chur\nDie Nacht ist lang",
		"source":   "https://example.org/words",
	}
	for k, v := range over {
		fields[k] = v
	}
	return answer(t, fields)
}

func TestSongWords(t *testing.T) {
	s, llm, runs := newStudio(wordsAnswer(t, nil))
	w, err := s.SongWords(t.Context(), WordsRequest{SongID: "song1", Query: " Nachtzug nach Chur  Gleisarbeiter ", Pages: wordPages})
	if err != nil {
		t.Fatal(err)
	}
	// Laid out like the app's own words, the page named as the search gave it.
	want := "[Verse 1]\nDer Zug fährt los\nIch weiss nicht wohin\n\n[Chorus]\nNach Chur, nach Chur\nDie Nacht ist lang"
	if w.Lyrics != want || w.Name != "Nachtzug nach Chur by Die Gleisarbeiter" || w.Language != "de" || w.Source != "https://example.org/words/" {
		t.Errorf("words %+v", w)
	}
	user := llm.lastUser(0)
	if !strings.Contains(user, "The song: Nachtzug nach Chur Gleisarbeiter") || !strings.Contains(user, "address: https://example.org/words/") {
		t.Errorf("request:\n%s", user)
	}
	// Three pages with something to read, a long one cut.
	if n := strings.Count(user, "<page>"); n != wordsPages {
		t.Errorf("%d pages in the request, want %d", n, wordsPages)
	}
	if n := utf8.RuneCountInString(user); n > wordsPageChars+1000 {
		t.Errorf("the request has %d characters: a long page was not cut", n)
	}
	if len(runs.runs) != 1 || runs.runs[0].Prompt != PromptWords || runs.runs[0].SongID != "song1" {
		t.Errorf("runs %+v", runs.runs)
	}
}

func TestSongWords_notFound(t *testing.T) {
	t.Run("the pages do not hold them", func(t *testing.T) {
		s, llm, _ := newStudio(wordsAnswer(t, map[string]any{"found": false, "lyrics": ""}))
		if _, err := s.SongWords(t.Context(), WordsRequest{Query: "Nachtzug nach Chur", Pages: wordPages}); !errors.Is(err, ErrNoWords) {
			t.Fatalf("SongWords: %v, want ErrNoWords", err)
		}
		// Not finding them is an answer, not a mistake to send back.
		if llm.calls() != 1 {
			t.Errorf("calls %d, want 1", llm.calls())
		}
	})

	t.Run("no page to read", func(t *testing.T) {
		s, llm, _ := newStudio()
		if _, err := s.SongWords(t.Context(), WordsRequest{Query: "Nachtzug nach Chur", Pages: wordPages[2:3]}); !errors.Is(err, ErrNoWords) {
			t.Fatalf("SongWords: %v, want ErrNoWords", err)
		}
		if llm.calls() != 0 {
			t.Errorf("the model was asked about no page")
		}
	})

	t.Run("no song named", func(t *testing.T) {
		s, _, _ := newStudio()
		if _, err := s.SongWords(t.Context(), WordsRequest{Query: " ", Pages: wordPages}); err == nil || errors.Is(err, ErrNoWords) {
			t.Fatalf("SongWords: %v, want a refusal of its own", err)
		}
	})
}

func TestSongWords_sentBack(t *testing.T) {
	for name, tc := range map[string]struct {
		over map[string]any
		want string
	}{
		"a snippet":           {map[string]any{"lyrics": "Der Zug fährt los\nIch weiss nicht wohin"}, "only a few lines"},
		"a source of its own": {map[string]any{"source": "https://example.org/made-up"}, `"source" must be the address`},
		"no source":           {map[string]any{"source": ""}, `"source" must be the address`},
	} {
		t.Run(name, func(t *testing.T) {
			s, llm, _ := newStudio(wordsAnswer(t, tc.over), wordsAnswer(t, nil))
			w, err := s.SongWords(t.Context(), WordsRequest{Query: "Nachtzug nach Chur", Pages: wordPages})
			if err != nil {
				t.Fatal(err)
			}
			if llm.calls() != 2 || !strings.Contains(llm.lastUser(1), tc.want) {
				t.Errorf("calls %d, the model was told %q, want it to hear %q", llm.calls(), llm.lastUser(1), tc.want)
			}
			if w.Source != "https://example.org/words/" {
				t.Errorf("words %+v", w)
			}
		})
	}

	// Words without any section get one, so every part of the app that reads sections finds one.
	t.Run("no sections", func(t *testing.T) {
		s, _, _ := newStudio(wordsAnswer(t, map[string]any{"lyrics": "eins\nzwei\ndrei\nvier", "name": ""}))
		w, err := s.SongWords(t.Context(), WordsRequest{Query: "Nachtzug nach Chur", Pages: wordPages})
		if err != nil {
			t.Fatal(err)
		}
		if w.Lyrics != "[Verse]\neins\nzwei\ndrei\nvier" || w.Name != "Nachtzug nach Chur" {
			t.Errorf("words %+v", w)
		}
	})
}
