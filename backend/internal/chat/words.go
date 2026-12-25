package chat

import (
	"context"
	"errors"
	"fmt"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

const (
	// wordsSuffix turns a song's name into a search for its words.
	wordsSuffix = " lyrics"
	// wordsRead is how many of the pages found are read in full: the first ones are the lyric sites.
	wordsRead = 3
)

// words are the words of the song the query names, on its reference: those kept, else looked up on the web now
// and kept from here on. Unlike a sound, words are never taken from what a model remembers, so here the web is
// asked unasked, once per song. api.ErrNoSearch where the web cannot be read, api.ErrNothingFound when no page
// holds them. title is the song's own name where the page was read just now; a reference keeps only the name
// with who the song is by, and that cannot be taken apart again ("Stand by Me").
func (c *Chat) words(ctx context.Context, songID, query string) (sheet store.Sheet, title string, err error) {
	key := store.SheetKey(query)
	kept, ok, err := c.store.FindSheet(ctx, key)
	if err != nil {
		return store.Sheet{}, "", err
	}
	if ok && kept.Lyrics != "" {
		return kept, "", c.store.UseSheet(ctx, kept.ID)
	}
	if c.search == nil || c.fetch == nil {
		return store.Sheet{}, "", api.ErrNoSearch
	}
	found, err := c.search.Search(ctx, query+wordsSuffix)
	if err != nil {
		if ctx.Err() != nil {
			return store.Sheet{}, "", err
		}
		c.log.WarnContext(ctx, "chat: web search failed", "song", songID, "err", err)
		return store.Sheet{}, "", api.ErrNothingFound
	}
	var pages []api.SearchResult
	for _, r := range found {
		if len(pages) == wordsRead {
			break
		}
		text, err := c.fetch.Fetch(ctx, r.URL)
		if err != nil {
			if ctx.Err() != nil {
				return store.Sheet{}, "", err
			}
			c.log.WarnContext(ctx, "chat: page not read", "song", songID, "url", r.URL, "err", err)
			continue
		}
		pages = append(pages, api.SearchResult{Title: r.Title, URL: r.URL, Content: text})
	}
	w, err := c.studio.SongWords(ctx, studio.WordsRequest{SongID: songID, Query: query, Pages: pages})
	if errors.Is(err, studio.ErrNoWords) {
		return store.Sheet{}, "", api.ErrNothingFound
	}
	if err != nil {
		return store.Sheet{}, "", err
	}
	// The reference of the song may be there already, with its sound and without its words, under the wording
	// asked for or under the name the model gives the song.
	canon := store.SheetKey(w.Name)
	if !ok && canon != key {
		if kept, ok, err = c.store.FindSheet(ctx, canon); err != nil {
			return store.Sheet{}, "", err
		}
	}
	// One kept under the song's very name is this song, whatever it was taken for when its sound was guessed at:
	// a second reference under the same key would hide this one's half.
	if ok && (kept.Kind == store.SheetSong || kept.Kind == "" || kept.Key == canon) {
		if kept.Kind != store.SheetSong {
			kept.Kind = store.SheetSong
			if err := c.store.RewriteSheet(ctx, kept); err != nil {
				return store.Sheet{}, "", err
			}
		}
		if err := c.store.AddSheetAlias(ctx, kept.ID, key); err != nil {
			return store.Sheet{}, "", err
		}
		if err := c.store.SetSheetLyrics(ctx, kept.ID, w.Lyrics, w.Language, w.Source); err != nil {
			return store.Sheet{}, "", err
		}
		if err := c.store.UseSheet(ctx, kept.ID); err != nil {
			return store.Sheet{}, "", err
		}
		sheet, err = c.store.Sheet(ctx, kept.ID)
		return sheet, w.Title, err
	}
	add := store.Sheet{
		SongID: songID, Kind: store.SheetSong, Name: w.Name, Key: canon,
		Lyrics: w.Lyrics, LyricsLanguage: w.Language, LyricsSource: w.Source,
	}
	// The wording asked for leads here too, unless it is another reference's own name (the artist's).
	if canon != key && key != "" && !ok {
		add.Aliases = []string{key}
	}
	sheet, err = c.store.AddSheet(ctx, add)
	return sheet, w.Title, err
}

// lookUpLyrics puts the words of a song that exists on a card, as a version of this song's text. They count when
// the song had no text that did.
func (t *turn) lookUpLyrics(query string) (string, error) {
	sheet, title, err := t.c.words(t.ctx, t.songID, query)
	switch {
	case errors.Is(err, api.ErrNoSearch):
		return refusal("the words of a song cannot be looked up here; say so"), nil
	case errors.Is(err, api.ErrNothingFound):
		return refusal("the words of %q were not found on the web; say so. Do NOT write them from memory", query), nil
	case err != nil:
		return "", err
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	lyrics, err := t.c.store.AddLyrics(t.ctx, t.songID, sheet.Lyrics, sheet.LyricsLanguage)
	if err != nil {
		return "", err
	}
	if err := t.card(store.ItemLyrics, lyrics.ID); err != nil {
		return "", err
	}
	// A song that begins with these words goes under the name of the song they are from, until it gets its own.
	// Words kept from an earlier look-up come without that name: the model, which was asked for the song, sets it.
	named := ""
	if th.Song.Title == "" {
		if title != "" {
			if err := t.c.store.SetTitle(t.ctx, t.songID, title); err != nil {
				return "", err
			}
		} else {
			named = fmt.Sprintf(" The song has no title yet: call %s with the name of the song these words are from.", toolSetTitle)
		}
	}
	// Words too long for one recording must not become the text that counts: no style could be written beside
	// them and nothing recorded, and the song would be stuck.
	if !studio.Recordable(sheet.Lyrics) {
		return fmt.Sprintf(`The words of %q are on a card, but they are too long to be recorded in one piece, so they do NOT count. `+
			`Tell the person, and shorten them with %s, base "latest" (for example: each chorus once, fewer verses), `+
			`unless the person asked for something that a %s call of this answer does anyway.`,
			sheet.Name, toolChangeLyrics, toolChangeLyrics) + named, nil
	}
	if th.Song.LyricsID != "" {
		return fmt.Sprintf(`The words of %q are on a card as a new text version. It does NOT count yet: the person takes it over `+
			`with "Use this". To change these words, call %s with base "latest".`, sheet.Name, toolChangeLyrics), nil
	}
	if err := t.c.store.UseLyrics(t.ctx, t.songID, lyrics.ID); err != nil {
		return "", err
	}
	t.changed()
	next := ""
	if th.Song.StyleID == "" {
		next = fmt.Sprintf(" The song has no style yet: call %s now, with how the person wants it to sound.", toolChangeStyle)
	}
	return fmt.Sprintf("The words of %q are on a card and count. To change them, call %s.%s%s Nothing was recorded.",
		sheet.Name, toolChangeLyrics, next, named), nil
}
