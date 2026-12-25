package chat

import (
	"cmp"
	"context"
	"strings"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

const (
	// searchSuffix turns a name into a search for how it sounds; the name alone finds shops and lyrics.
	searchSuffix = " musical style instrumentation production"
	// perSearch is how many pages of one search go on to the studio, so that a second search is not crowded out
	// by the first.
	perSearch = 4
)

// articles open the name of many an act, and are what people leave out of it.
var articles = []string{"the ", "die ", "der ", "das ", "les ", "los "}

// bareAct is an act's key without the article it opens with.
func bareAct(key string) string {
	for _, a := range articles {
		if rest, ok := strings.CutPrefix(key, a); ok {
			return rest
		}
	}
	return key
}

// findSheet is the reference kept under the key, or the one of an artist kept without the article of their name:
// "die toten hosen" finds "toten hosen".
func (c *Chat) findSheet(ctx context.Context, key string) (store.Sheet, bool, error) {
	kept, ok, err := c.store.FindSheet(ctx, key)
	bare := bareAct(key)
	if err != nil || ok || bare == key {
		return kept, ok, err
	}
	kept, ok, err = c.store.FindSheet(ctx, bare)
	if err != nil || !ok || kept.Kind != store.SheetArtist {
		return store.Sheet{}, false, err
	}
	return kept, true, nil
}

// reference is how what the query names sounds: the reference kept for it, else one written now from what the
// writing model knows and kept from here on. fresh says it was written now. The web is never asked: whether what
// the model knows is good enough is the person's to judge, who has it read up with ReadUp.
//
// song says the query names one particular song. songID is the song that asks.
func (c *Chat) reference(ctx context.Context, songID, query string, song bool) (sheet store.Sheet, fresh bool, err error) {
	key := store.SheetKey(query)
	kept, ok, err := c.findSheet(ctx, key)
	if err != nil {
		return store.Sheet{}, false, err
	}
	if ok && kept.Traits != "" {
		return kept, false, c.store.UseSheet(ctx, kept.ID)
	}
	written, err := c.studio.StyleSheet(ctx, studio.SheetRequest{SongID: songID, Query: query})
	if err != nil {
		return store.Sheet{}, false, err
	}
	// The model names what it described in its own spelling, and that may be kept under it already. A song it
	// did not know is described as its artist: the song's wording must not lead there, or the song could never
	// be looked up for itself.
	//
	// A guess stays under what was asked. A band the model does not know may come back as the genre it guesses
	// at ("Indie Rock"): under that name the guess would become what the genre itself is kept as, or the band
	// another name for a reference that is no guess.
	if !written.Known && store.SheetKey(written.Name) != key && key != "" {
		written.Name = cmp.Or(written.Asked, query)
	}
	canon := store.SheetKey(written.Name)
	same := song == (written.Kind == store.SheetSong)
	if canon != key {
		named, found, err := c.findSheet(ctx, canon)
		if err != nil {
			return store.Sheet{}, false, err
		}
		if found && named.Traits != "" {
			if same {
				if err := c.store.AddSheetAlias(ctx, named.ID, key); err != nil {
					return store.Sheet{}, false, err
				}
			}
			return named, false, c.store.UseSheet(ctx, named.ID)
		}
		if found && !ok {
			kept, ok = named, true
		}
	}
	// A reference that holds a song's words and nothing about its sound yet gets the sound now. So does one kept
	// under the very name that was written under, whatever kind either side took it for: two references under
	// one key would each hide the other's half.
	if ok && (same || canon == kept.Key) {
		if kept.Lyrics == "" || written.Kind == store.SheetSong {
			kept.Kind = written.Kind
		}
		kept.Summary, kept.Traits, kept.Known, kept.Sources = written.Summary, written.Traits, written.Known, nil
		if err := c.store.RewriteSheet(ctx, kept); err != nil {
			return store.Sheet{}, false, err
		}
		return kept, true, c.store.UseSheet(ctx, kept.ID)
	}
	add := store.Sheet{
		SongID: songID, Kind: written.Kind, Name: written.Name, Key: canon,
		Summary: written.Summary, Traits: written.Traits, Known: written.Known,
	}
	if same && canon != key && key != "" {
		add.Aliases = []string{key}
	}
	sheet, err = c.store.AddSheet(ctx, add)
	return sheet, true, err
}

// ReadUp has a reference read up on the web and its sound written again from the pages found. api.ErrNoSearch
// where there is no web search, api.ErrNothingFound when the search gave no page: the reference then stays as it
// was.
func (c *Chat) ReadUp(ctx context.Context, id string) (store.Sheet, error) {
	sh, err := c.store.Sheet(ctx, id)
	if err != nil {
		return store.Sheet{}, err
	}
	if c.search == nil {
		return store.Sheet{}, api.ErrNoSearch
	}
	queries := []string{sh.Name + searchSuffix}
	if sh.Kind == store.SheetSong {
		queries = append(queries, sh.Name) // the page about the song rather than about its genre
	}
	var results []api.SearchResult
	for _, q := range queries {
		found, err := c.search.Search(ctx, q)
		if err != nil {
			if ctx.Err() != nil {
				return store.Sheet{}, err
			}
			c.log.WarnContext(ctx, "chat: web search failed", "sheet", id, "err", err)
			continue
		}
		results = append(results, found[:min(len(found), perSearch)]...)
	}
	if len(results) == 0 {
		return store.Sheet{}, api.ErrNothingFound
	}
	written, err := c.studio.StyleSheet(ctx, studio.SheetRequest{SongID: sh.SongID, Query: sh.Name, Results: results})
	if err != nil {
		return store.Sheet{}, err
	}
	// A song the pages say too little about comes back described as its artist. Under the song's name that
	// would be the artist's sound, kept for good: the reference stays as it was.
	// Any other kind is put right by what was read: a band guessed at as a genre is an artist once pages say so.
	if sh.Kind == store.SheetSong && written.Kind != "" && written.Kind != store.SheetSong {
		return store.Sheet{}, api.ErrNothingFound
	}
	was := sh.Kind
	if written.Kind != "" {
		sh.Kind = written.Kind
	}
	sh.Summary, sh.Traits, sh.Sources = written.Summary, written.Traits, written.Sources
	// Read from pages it is no guess any more, whatever the model says of what it knew before.
	sh.Known = written.Known || len(written.Sources) > 0
	if err := c.store.RewriteSheet(ctx, sh); err != nil {
		return store.Sheet{}, err
	}
	name, err := c.spelling(ctx, sh, was, written)
	if err != nil {
		return store.Sheet{}, err
	}
	if name != sh.Name {
		if err := c.store.RenameSheet(ctx, id, name); err != nil {
			return store.Sheet{}, err
		}
	}
	return c.store.Sheet(ctx, id)
}

// spelling is the name a reference goes by once it was read up: its own with the capitals put right, or for an
// artist kept without the article of their name the whole of it ("toten hosen", "Die Toten Hosen"), unless that
// leads to another reference already. was is the kind it was kept as: a genre does not become the band called
// after it.
func (c *Chat) spelling(ctx context.Context, sh store.Sheet, was string, written studio.Sheet) (string, error) {
	key := store.SheetKey(written.Name)
	if key == sh.Key && key != "" {
		return written.Name, nil
	}
	if was == store.SheetArtist && written.Kind == store.SheetArtist && key != sh.Key && bareAct(key) == sh.Key {
		other, found, err := c.store.FindSheet(ctx, key)
		if err != nil {
			return "", err
		}
		if !found || other.ID == sh.ID {
			return written.Name, nil
		}
	}
	if written.Asked != "" && store.SheetKey(written.Asked) == sh.Key {
		return written.Asked, nil
	}
	return sh.Name, nil
}
