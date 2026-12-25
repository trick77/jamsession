package studio

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

const (
	// sheetPages and pageChars bound what of a web search reaches the model: the first pages carry the answer, and
	// a page's opening says how something sounds long before its end does.
	sheetPages = 8
	pageChars  = 2500
	// sheetSources is how many pages a sheet may name; its card has room for no more.
	sheetSources = 4
	// traitsMin is the least a sheet's traits need to still say genre, voice and instruments; traitsMax keeps them
	// a reference and not an essay.
	traitsMin = 40
	traitsMax = 1200
)

// SheetRequest asks for a style sheet.
type SheetRequest struct {
	// SongID is the song the call is recorded under.
	SongID string
	// Query is what was named: a song, an artist or a genre.
	Query string
	// Results are the pages a web search found; none to have the sheet written from what the model knows.
	Results []api.SearchResult
}

// Sheet is how a named song, artist or genre sounds. It is a store.Sheet before it is stored.
type Sheet struct {
	// Kind is what the sheet describes: store.SheetSong, SheetArtist or SheetGenre, or empty when the model did
	// not say. It need not be what was asked for: a song the model does not know by an artist it does is described
	// as the artist.
	Kind string
	// Name is what the sheet describes, spelled the way it officially is.
	Name string
	// Asked is the query with its capitals put right; the query itself where the model changed more than that.
	Asked string
	// Known says the model could describe the very thing that was named, and did not guess from its name. A model
	// that does not say counts as guessing.
	Known bool
	// Summary is the sound for the reader, without studio words.
	Summary string
	// Traits is the sound for the writing model: English, and without any artist, band, song or album name.
	Traits string
	// Sources are the pages of the request the sheet was written from, at most four.
	Sources []store.Source
}

// StyleSheet writes down how what the query names sounds: from what the model knows, or from the pages given and,
// where they say nothing, from what it knows. The traits never carry a name: they end up in front of the music
// model, which must not be given one.
func (s *Studio) StyleSheet(ctx context.Context, req SheetRequest) (Sheet, error) {
	query := oneLine(req.Query)
	if query == "" {
		return Sheet{}, errors.New("studio: nothing to look up")
	}
	results := usablePages(req.Results)
	var out Sheet
	err := s.ask(ctx, req.SongID, PromptSheet, sheetSystem, sheetUser(query, results), func(raw string, last bool) error {
		var a struct {
			Kind    string   `json:"kind"`
			Name    string   `json:"name"`
			Asked   string   `json:"asked"`
			Names   []string `json:"names"`
			Known   *bool    `json:"known"`
			Summary text     `json:"summary"`
			Traits  text     `json:"traits"`
			Sources []string `json:"sources"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		asked := cleanName(a.Asked)
		if store.SheetKey(asked) != store.SheetKey(query) {
			asked = query
		}
		name := cleanName(a.Name)
		if name == "" {
			name = asked
		}
		summary := oneLine(stripPictographs(string(a.Summary)))
		if summary == "" {
			return errors.New("the summary is missing")
		}
		traits := oneLine(stripPictographs(string(a.Traits)))
		names := sheetNames(a.Kind, query, name, a.Names)
		if found := namedIn(traits, names); len(found) > 0 {
			if !last {
				return fmt.Errorf("the traits name %s; they must not carry any artist, band, song or album name, "+
					"not even in a comparison. Describe what is heard instead", strings.Join(found, ", "))
			}
			traits = rebuild(traits, func(p string) bool { return len(namedIn(p, names)) > 0 })
		}
		if utf8.RuneCountInString(traits) < traitsMin {
			return errors.New("the traits are missing or say too little")
		}
		kind := strings.ToLower(strings.TrimSpace(a.Kind))
		if kind != store.SheetSong && kind != store.SheetArtist && kind != store.SheetGenre {
			kind = ""
		}
		out = Sheet{
			Kind:    kind,
			Name:    name,
			Asked:   asked,
			Known:   a.Known != nil && *a.Known,
			Summary: summary,
			Traits:  shorten(traits, traitsMax),
			Sources: usedSources(a.Sources, results),
		}
		return nil
	})
	return out, err
}

// usablePages are the pages worth showing the model: those with an address and something to read, each once.
func usablePages(results []api.SearchResult) []api.SearchResult {
	seen := map[string]bool{}
	var out []api.SearchResult
	for _, r := range results {
		key := pageKey(r.URL)
		if key == "" || seen[key] || strings.TrimSpace(r.Title+r.Content) == "" {
			continue
		}
		seen[key] = true
		out = append(out, r)
		if len(out) == sheetPages {
			break
		}
	}
	return out
}

// pageKey is a page's address as two spellings of it compare equal.
func pageKey(url string) string {
	return strings.TrimRight(strings.TrimSpace(url), "/")
}

// usedSources are the pages the model says it used, as far as they are pages it was given: an address it made up
// or changed is no source. Titles come from the search, not from the model.
func usedSources(urls []string, results []api.SearchResult) []store.Source {
	out := []store.Source{}
	seen := map[string]bool{}
	for _, u := range urls {
		key := pageKey(u)
		i := slices.IndexFunc(results, func(r api.SearchResult) bool { return pageKey(r.URL) == key })
		if key == "" || i < 0 || seen[key] {
			continue
		}
		seen[key] = true
		r := results[i]
		title := oneLine(r.Title)
		if title == "" {
			title = strings.TrimSpace(r.URL)
		}
		out = append(out, store.Source{Title: title, URL: strings.TrimSpace(r.URL)})
		if len(out) == sheetSources {
			break
		}
	}
	return out
}

// cleanName is a name as the model gave it, on one line and without the quotes it may have put around it.
func cleanName(s string) string {
	s = swiss(oneLine(stripPictographs(s)))
	return strings.TrimSpace(strings.Trim(s, `"“”„«»*`))
}

// wordsOf splits text into its words, lowercased.
func wordsOf(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// sheetNames lists what the traits of a sheet must not say, each as the words it is made of: every name the model
// listed, and, unless a genre was looked up, the query and the sheet's name. A genre's name is the one thing the
// traits have to say, so there only the listed names count. A name counts only whole, never by a word taken out of
// it: acts are called by the very words that describe music ("Electric Light Orchestra", "Deep Purple").
func sheetNames(kind, query, name string, listed []string) [][]string {
	var out [][]string
	add := func(words []string) {
		if len(words) > 0 && !slices.ContainsFunc(out, func(have []string) bool { return slices.Equal(have, words) }) {
			out = append(out, words)
		}
	}
	for _, n := range listed {
		add(wordsOf(n))
	}
	if strings.EqualFold(strings.TrimSpace(kind), store.SheetGenre) {
		return out
	}
	add(wordsOf(query))
	add(wordsOf(name))
	return out
}

// namedIn lists the names the text says, as whole words in a row.
func namedIn(text string, names [][]string) []string {
	words := wordsOf(text)
	var found []string
	for _, name := range names {
		for i := 0; i+len(name) <= len(words); i++ {
			if slices.Equal(words[i:i+len(name)], name) {
				found = append(found, strings.Join(name, " "))
				break
			}
		}
	}
	return found
}
