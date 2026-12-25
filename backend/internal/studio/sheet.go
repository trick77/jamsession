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
	// nameWordMin is the least a single word of a name needs to be looked for by itself. Shorter ones ("Yes", "Air")
	// are common words; they are caught only as the whole name.
	nameWordMin = 4
)

// Sheet kinds: what a style sheet was looked up for.
const (
	kindSong   = "song"
	kindArtist = "artist"
	kindGenre  = "genre"
)

// SheetRequest asks for a style sheet.
type SheetRequest struct {
	// SongID is the song the call is recorded under.
	SongID string
	// Query is what was named: a song, an artist or a genre.
	Query string
	// Results are the pages a web search found; none when the web could not be asked.
	Results []api.SearchResult
}

// Sheet is how a named song, artist or genre sounds. It is a store.Sheet before it is stored.
type Sheet struct {
	// Name is what was looked up, as the reader would say it.
	Name string
	// Summary is the sound for the reader: German, without studio words.
	Summary string
	// Traits is the sound for the writing model: English, and without any artist, band, song or album name.
	Traits string
	// Sources are the pages of the request the sheet was written from, at most four.
	Sources []store.Source
}

// StyleSheet writes down how what the query names sounds, from the pages given and, where they say nothing, from
// what the model knows. The traits never carry a name: they end up in front of the music model, which must not be
// given one.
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
			Names   []string `json:"names"`
			Summary text     `json:"summary"`
			Traits  text     `json:"traits"`
			Sources []string `json:"sources"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		name := cleanName(a.Name)
		if name == "" {
			name = query
		}
		summary := swiss(oneLine(stripPictographs(string(a.Summary))))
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
		out = Sheet{
			Name:    name,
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

// nameStops are words inside a name or a query that name nothing by themselves.
var nameStops = map[string]bool{
	"the": true, "and": true, "feat": true, "featuring": true, "from": true, "with": true, "like": true,
	"style": true, "song": true, "songs": true, "band": true, "music": true, "album": true, "sound": true,
	"von": true, "vom": true, "der": true, "die": true, "das": true, "den": true, "dem": true, "des": true,
	"und": true, "mit": true, "wie": true, "nach": true, "stil": true, "lied": true, "musik": true, "eine": true,
	"einem": true, "einen": true, "einer": true, "aber": true, "oder": true, "that": true, "this": true,
}

// wordsOf splits text into its words, lowercased.
func wordsOf(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// sheetNames lists what the traits of a sheet must not say, each as the words it is made of: every name the model
// listed, and, unless a genre was looked up, the words of the query and of the sheet's name. A genre's name is the
// one thing the traits have to say, so there only the listed names count.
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
	if strings.EqualFold(strings.TrimSpace(kind), kindGenre) {
		return out
	}
	for _, said := range []string{query, name} {
		words := wordsOf(said)
		if len(words) <= 2 {
			add(words) // a short name is looked for whole, however short its words
		}
		for _, w := range words {
			if utf8.RuneCountInString(w) >= nameWordMin && !nameStops[w] {
				add([]string{w})
			}
		}
	}
	return out
}

// namedIn lists the names the text says, as whole words in a row; a plural or possessive s does not hide one.
func namedIn(text string, names [][]string) []string {
	words := wordsOf(text)
	var found []string
	for _, name := range names {
		for i := 0; i+len(name) <= len(words); i++ {
			if sameWords(words[i:i+len(name)], name) {
				found = append(found, strings.Join(name, " "))
				break
			}
		}
	}
	return found
}

// sameWords compares a run of words with a name; the name's last word may carry an s.
func sameWords(run, name []string) bool {
	last := len(name) - 1
	if !slices.Equal(run[:last], name[:last]) {
		return false
	}
	return run[last] == name[last] || run[last] == name[last]+"s"
}
