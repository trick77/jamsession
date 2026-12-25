package store

import (
	"errors"
	"slices"
	"testing"
)

func TestSheets(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))

	sources := []Source{{Title: "Gleisarbeiter", URL: "https://example.org/gleisarbeiter"}, {Title: "Chur", URL: "https://example.org/chur"}}
	kept := must[Sheet](t)(s.AddSheet(ctx, Sheet{ID: "mine", SongID: song.ID, Name: "Nachtzug nach Chur von den Gleisarbeitern",
		Summary: "langsam, warm", Traits: "slow, warm female vocal", Sources: sources}))
	if kept.ID == "mine" || len(kept.ID) != 32 || kept.CreatedAt.IsZero() || kept.Saved || !slices.Equal(kept.Sources, sources) {
		t.Fatalf("AddSheet: %#v", kept)
	}
	got := must[Sheet](t)(s.Sheet(ctx, kept.ID))
	if got.SongID != song.ID || got.Name != kept.Name || got.Summary != kept.Summary || got.Traits != kept.Traits ||
		!slices.Equal(got.Sources, sources) || got.Saved || !got.CreatedAt.Equal(kept.CreatedAt) {
		t.Fatalf("Sheet: got %#v, want %#v", got, kept)
	}

	// No sources is an empty list, in the row and in what is read back.
	plain := must[Sheet](t)(s.AddSheet(ctx, Sheet{SongID: song.ID, Name: "Folk", Summary: "akustisch", Traits: "acoustic"}))
	var stored string
	check(t, s.db.QueryRowContext(ctx, `SELECT sources FROM sheets WHERE id = ?`, plain.ID).Scan(&stored))
	if read := must[Sheet](t)(s.Sheet(ctx, plain.ID)); stored != "[]" || plain.Sources == nil || read.Sources == nil || len(read.Sources) != 0 {
		t.Errorf("nil sources: stored %q, returned %#v, read %#v, want [] everywhere", stored, plain.Sources, read.Sources)
	}

	// A sheet may be looked up for no song, and arrive saved.
	free := must[Sheet](t)(s.AddSheet(ctx, Sheet{Name: "Schlager", Summary: "s", Traits: "t", Saved: true}))
	if read := must[Sheet](t)(s.Sheet(ctx, free.ID)); read.SongID != "" || !read.Saved {
		t.Errorf("a sheet without song: %#v", read)
	}
	foreign := must[Sheet](t)(s.AddSheet(ctx, Sheet{SongID: other.ID, Name: "Trap", Summary: "s", Traits: "t"}))
	if _, err := s.AddSheet(ctx, Sheet{SongID: "nope", Name: "x", Summary: "s", Traits: "t"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddSheet for an unknown song: %v, want ErrNotFound", err)
	}
	if _, err := s.Sheet(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Sheet for an unknown id: %v, want ErrNotFound", err)
	}
	if err := s.SaveSheet(ctx, "nope", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("SaveSheet for an unknown id: %v, want ErrNotFound", err)
	}

	check(t, s.SaveSheet(ctx, kept.ID, true))
	check(t, s.SaveSheet(ctx, foreign.ID, true))
	check(t, s.SaveSheet(ctx, foreign.ID, false))
	saved := must[[]Sheet](t)(s.SavedSheets(ctx))
	if len(saved) != 2 || saved[0].ID != free.ID || saved[1].ID != kept.ID || !saved[1].Saved || !slices.Equal(saved[1].Sources, sources) {
		t.Fatalf("SavedSheets: %#v, want the two saved, newest first", saved)
	}

	// The thread shows the sheets its cards name: in thread order, each once, whoever they were looked up for, and
	// none for a card whose sheet is gone or for another kind of card naming the same row.
	gone := must[Sheet](t)(s.AddSheet(ctx, Sheet{SongID: other.ID, Name: "Polka", Summary: "s", Traits: "t"}))
	for _, it := range []Item{
		{Kind: ItemUser, Text: "wie Nachtzug nach Chur"},
		{Kind: ItemSheet, Ref: free.ID},
		{Kind: ItemSheet, Ref: gone.ID},
		{Kind: ItemSheet, Ref: kept.ID},
		{Kind: ItemSheet, Ref: free.ID},
		{Kind: ItemSheet, Ref: "nope"},
		{Kind: ItemStyle, Ref: plain.ID},
	} {
		it.SongID = song.ID
		must[Item](t)(s.AddItem(ctx, it))
	}
	must[Item](t)(s.AddItem(ctx, Item{SongID: other.ID, Kind: ItemSheet, Ref: foreign.ID}))
	check(t, s.DeleteSong(ctx, other.ID))
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Sheets) != 2 || th.Sheets[0].ID != free.ID || th.Sheets[1].ID != kept.ID || !slices.Equal(th.Sheets[1].Sources, sources) {
		t.Fatalf("Thread sheets: %#v, want the free one, then the kept one", th.Sheets)
	}

	// Deleting a song takes its sheets that nobody saved and lets go of the saved ones.
	for _, id := range []string{foreign.ID, gone.ID} {
		if _, err := s.Sheet(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("an unsaved sheet of a deleted song: %v, want ErrNotFound", err)
		}
	}
	check(t, s.DeleteSong(ctx, song.ID))
	if _, err := s.Sheet(ctx, plain.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unsaved sheet of a deleted song: %v, want ErrNotFound", err)
	}
	if read := must[Sheet](t)(s.Sheet(ctx, kept.ID)); read.SongID != "" || !read.Saved || read.Name != kept.Name {
		t.Errorf("a saved sheet of a deleted song: %#v, want it kept, without song", read)
	}
	if saved := must[[]Sheet](t)(s.SavedSheets(ctx)); len(saved) != 2 {
		t.Errorf("SavedSheets after the deletes: %#v, want both still", saved)
	}
	// An unknown song deletes nothing: the sheets without a song are not "its".
	if err := s.DeleteSong(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteSong for an empty id: %v, want ErrNotFound", err)
	}
	if _, err := s.Sheet(ctx, free.ID); err != nil {
		t.Errorf("a sheet without song after deleting an unknown song: %v", err)
	}
}

// A style version remembers the sheet it was written from.
func TestStyleSheetID(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	sh := must[Sheet](t)(s.AddSheet(ctx, Sheet{SongID: song.ID, Name: "Folk", Summary: "s", Traits: "t"}))
	st := must[Style](t)(s.AddStyle(ctx, Style{SongID: song.ID, Summary: "warm", Caption: "warm folk", SheetID: sh.ID}))
	bare := must[Style](t)(s.AddStyle(ctx, Style{SongID: song.ID, Summary: "kalt", Caption: "cold wave"}))
	if got := must[Style](t)(s.Style(ctx, st.ID)); got != st || got.SheetID != sh.ID {
		t.Errorf("Style: got %#v, want %#v", got, st)
	}
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Styles) != 2 || th.Styles[0] != st || th.Styles[1] != bare || th.Styles[1].SheetID != "" {
		t.Errorf("Thread styles: %#v", th.Styles)
	}
}
