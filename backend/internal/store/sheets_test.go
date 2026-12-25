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
	kept := must[Sheet](t)(s.AddSheet(ctx, Sheet{ID: "mine", SongID: song.ID, Kind: SheetSong, Name: "Nachtzug nach Chur, von den Gleisarbeitern",
		Summary: "slow, warm", Traits: "slow, warm female vocal", Sources: sources}))
	if kept.ID == "mine" || len(kept.ID) != 32 || kept.CreatedAt.IsZero() || kept.Saved || !slices.Equal(kept.Sources, sources) ||
		kept.Key != "nachtzug nach chur von den gleisarbeitern" || !kept.UsedAt.Equal(kept.CreatedAt) {
		t.Fatalf("AddSheet: %#v", kept)
	}
	got := must[Sheet](t)(s.Sheet(ctx, kept.ID))
	if got.SongID != song.ID || got.Kind != SheetSong || got.Name != kept.Name || got.Key != kept.Key || got.Summary != kept.Summary ||
		got.Traits != kept.Traits || got.Known || !slices.Equal(got.Sources, sources) || got.Saved || len(got.Aliases) != 0 ||
		!got.CreatedAt.Equal(kept.CreatedAt) || !got.UsedAt.Equal(kept.UsedAt) {
		t.Fatalf("Sheet: got %#v, want %#v", got, kept)
	}

	// No sources is an empty list, in the row and in what is read back.
	plain := must[Sheet](t)(s.AddSheet(ctx, Sheet{SongID: song.ID, Kind: SheetGenre, Name: "Folk", Summary: "acoustic", Traits: "acoustic", Known: true}))
	var stored string
	check(t, s.db.QueryRowContext(ctx, `SELECT sources FROM sheets WHERE id = ?`, plain.ID).Scan(&stored))
	if read := must[Sheet](t)(s.Sheet(ctx, plain.ID)); stored != "[]" || plain.Sources == nil || read.Sources == nil || len(read.Sources) != 0 || !read.Known {
		t.Errorf("nil sources: stored %q, returned %#v, read %#v, want [] everywhere", stored, plain.Sources, read.Sources)
	}

	// A reference may be looked up for no song, and arrive pinned.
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
	for name, err := range map[string]error{
		"SaveSheet":      s.SaveSheet(ctx, "nope", true),
		"UseSheet":       s.UseSheet(ctx, "nope"),
		"RewriteSheet":   s.RewriteSheet(ctx, Sheet{ID: "nope"}),
		"RenameSheet":    s.RenameSheet(ctx, "nope", "x"),
		"SetSheetLyrics": s.SetSheetLyrics(ctx, "nope", "la", "de", ""),
		"AddSheetAlias":  s.AddSheetAlias(ctx, "nope", "x"),
		"DeleteSheet":    s.DeleteSheet(ctx, "nope"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s for an unknown id: %v, want ErrNotFound", name, err)
		}
	}

	check(t, s.SaveSheet(ctx, kept.ID, true))
	check(t, s.SaveSheet(ctx, foreign.ID, true))
	check(t, s.SaveSheet(ctx, foreign.ID, false))
	saved := must[[]Sheet](t)(s.SavedSheets(ctx))
	if len(saved) != 2 || saved[0].ID != free.ID || saved[1].ID != kept.ID || !saved[1].Saved || !slices.Equal(saved[1].Sources, sources) {
		t.Fatalf("SavedSheets: %#v, want the two pinned, the one used last first", saved)
	}

	// The thread shows the references its cards name: in thread order, each once, whoever they were looked up for,
	// and none for a card whose reference is gone or for another kind of card naming the same row.
	for _, it := range []Item{
		{Kind: ItemUser, Text: "wie Nachtzug nach Chur"},
		{Kind: ItemSheet, Ref: free.ID},
		{Kind: ItemSheet, Ref: foreign.ID},
		{Kind: ItemSheet, Ref: kept.ID},
		{Kind: ItemSheet, Ref: free.ID},
		{Kind: ItemSheet, Ref: "nope"},
		{Kind: ItemStyle, Ref: plain.ID},
	} {
		it.SongID = song.ID
		must[Item](t)(s.AddItem(ctx, it))
	}
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Sheets) != 3 || th.Sheets[0].ID != free.ID || th.Sheets[1].ID != foreign.ID || th.Sheets[2].ID != kept.ID {
		t.Fatalf("Thread sheets: %#v, want the free one, the foreign one, then the kept one", th.Sheets)
	}

	// A reference outlives the song it was looked up for, pinned or not.
	check(t, s.DeleteSong(ctx, other.ID))
	if read := must[Sheet](t)(s.Sheet(ctx, foreign.ID)); read.SongID != "" || read.Name != "Trap" {
		t.Errorf("a reference of a deleted song: %#v, want it kept, without song", read)
	}
	if all := must[[]Sheet](t)(s.Sheets(ctx)); len(all) != 4 {
		t.Errorf("Sheets: %d, want all four", len(all))
	}
	if err := s.DeleteSong(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteSong for an empty id: %v, want ErrNotFound", err)
	}
}

// A reference is found again by any wording that led to it, and the one used last wins.
// A reference from before keys were kept got its key from the migration, which can only lowercase ASCII and trim.
// Opening the store gives it the key its name has, or it would be looked up anew and stored twice.
func TestOpen_keysOldSheets(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, name := range []string{"Synth-Pop", "Die Ärzte", "Bossa"} {
		sh := must[Sheet](t)(s.AddSheet(ctx, Sheet{Name: name, Summary: "x", Traits: "y"}))
		ids[name] = sh.ID
		if _, err := s.db.ExecContext(ctx, `UPDATE sheets SET key = lower(trim(name)) WHERE id = ?`, sh.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := s.FindSheet(ctx, SheetKey("Die Ärzte")); ok {
		t.Fatal("the migration's key already finds it: the test proves nothing")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for name, id := range ids {
		got, ok, err := s.FindSheet(ctx, SheetKey(name))
		if err != nil || !ok || got.ID != id {
			t.Errorf("FindSheet(%q) = %+v, %v, %v, want the sheet from before", name, got, ok, err)
		}
	}
}

func TestSheets_foundAgain(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()

	for in, want := range map[string]string{
		"  Die Toten Hosen ": "die toten hosen",
		"AC/DC":              "ac dc",
		"«Tage wie diese», von den Toten Hosen": "tage wie diese von den toten hosen",
		"?!": "",
	} {
		if got := SheetKey(in); got != want {
			t.Errorf("SheetKey(%q) = %q, want %q", in, got, want)
		}
	}

	band := must[Sheet](t)(s.AddSheet(ctx, Sheet{Kind: SheetArtist, Name: "Die Toten Hosen", Summary: "loud", Traits: "fast punk rock",
		Known: true, Aliases: []string{"toten hosen"}}))
	for _, key := range []string{"die toten hosen", "toten hosen"} {
		if got, ok, err := s.FindSheet(ctx, key); err != nil || !ok || got.ID != band.ID {
			t.Errorf("FindSheet(%q): %#v, %v, %v, want the band", key, got, ok, err)
		}
	}
	for _, key := range []string{"", "hosen", "die toten"} {
		if got, ok, err := s.FindSheet(ctx, key); err != nil || ok {
			t.Errorf("FindSheet(%q): %#v, %v, %v, want none", key, got, ok, err)
		}
	}

	// An alias is added once; the key itself and nothing are none.
	for _, key := range []string{"dth", "dth", "die toten hosen", ""} {
		check(t, s.AddSheetAlias(ctx, band.ID, key))
	}
	if got := must[Sheet](t)(s.Sheet(ctx, band.ID)); !slices.Equal(got.Aliases, []string{"toten hosen", "dth"}) {
		t.Errorf("aliases: %#v, want toten hosen, dth", got.Aliases)
	}
	if got, ok, _ := s.FindSheet(ctx, "dth"); !ok || got.ID != band.ID {
		t.Errorf("FindSheet by a new alias: %#v, %v", got, ok)
	}

	// Two of one key, as rows from before keys were kept can be: the one used last is found.
	twin := must[Sheet](t)(s.AddSheet(ctx, Sheet{Kind: SheetArtist, Name: "die toten hosen", Summary: "s", Traits: "t"}))
	if got, _, _ := s.FindSheet(ctx, "die toten hosen"); got.ID != twin.ID {
		t.Errorf("FindSheet with two of a key: %s, want the newer %s", got.ID, twin.ID)
	}
	check(t, s.UseSheet(ctx, band.ID))
	if got, _, _ := s.FindSheet(ctx, "die toten hosen"); got.ID != band.ID {
		t.Errorf("FindSheet after UseSheet: %s, want the one used last %s", got.ID, band.ID)
	}
	if all := must[[]Sheet](t)(s.Sheets(ctx)); len(all) != 2 || all[0].ID != band.ID {
		t.Errorf("Sheets: %#v, want the one used last first", all)
	}
}

// What a reference says can be written again and its song's words kept; deleting it lets go of what named it.
func TestRenameSheet(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	sh := must[Sheet](t)(s.AddSheet(ctx, Sheet{Kind: SheetArtist, Name: "toten hosen", Summary: "s", Traits: "t", Aliases: []string{"dth", "die toten hosen"}}))
	check(t, s.RenameSheet(ctx, sh.ID, "Die Toten Hosen"))
	got := must[Sheet](t)(s.Sheet(ctx, sh.ID))
	// The old name leads here still, and the new one is no longer a mere alias.
	if got.Name != "Die Toten Hosen" || got.Key != "die toten hosen" || !slices.Equal(got.Aliases, []string{"dth", "toten hosen"}) {
		t.Errorf("renamed: %#v", got)
	}
}

func TestSheets_rewriteLyricsDelete(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	other := must[Song](t)(s.CreateSong(ctx, ""))
	sh := must[Sheet](t)(s.AddSheet(ctx, Sheet{SongID: song.ID, Kind: SheetArtist, Name: "Die Gleisarbeiter", Summary: "vague", Traits: "some rock"}))

	read := []Source{{Title: "Gleisarbeiter", URL: "https://example.org/g"}}
	check(t, s.RewriteSheet(ctx, Sheet{ID: sh.ID, Kind: SheetSong, Name: "ignored", Summary: "slow and wide", Traits: "slow, wide", Known: true, Sources: read}))
	check(t, s.SetSheetLyrics(ctx, sh.ID, "[Verse]\nla la", "de", "https://example.org/words"))
	got := must[Sheet](t)(s.Sheet(ctx, sh.ID))
	if got.Name != sh.Name || got.Key != sh.Key || got.Kind != SheetSong || got.Summary != "slow and wide" || got.Traits != "slow, wide" ||
		!got.Known || !slices.Equal(got.Sources, read) || got.Lyrics != "[Verse]\nla la" || got.LyricsLanguage != "de" ||
		got.LyricsSource != "https://example.org/words" {
		t.Fatalf("after RewriteSheet and SetSheetLyrics: %#v", got)
	}

	// Songs counts the songs with a style written from it, each once.
	for _, id := range []string{song.ID, song.ID, other.ID} {
		must[Style](t)(s.AddStyle(ctx, Style{SongID: id, Summary: "s", Caption: "c", SheetID: sh.ID}))
	}
	must[Item](t)(s.AddItem(ctx, Item{SongID: song.ID, Kind: ItemSheet, Ref: sh.ID}))
	must[Item](t)(s.AddItem(ctx, Item{SongID: song.ID, Kind: ItemStyle, Ref: sh.ID}))
	if got := must[Sheet](t)(s.Sheet(ctx, sh.ID)); got.Songs != 2 {
		t.Errorf("Songs = %d, want 2", got.Songs)
	}

	check(t, s.DeleteSheet(ctx, sh.ID))
	if _, err := s.Sheet(ctx, sh.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted reference: %v, want ErrNotFound", err)
	}
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	if len(th.Sheets) != 0 || len(th.Items) != 1 || th.Items[0].Kind != ItemStyle {
		t.Errorf("thread after the delete: sheets %#v, items %#v, want the sheet's card gone and the other left", th.Sheets, th.Items)
	}
	for _, st := range th.Styles {
		if st.SheetID != "" {
			t.Errorf("style %s still names the deleted reference", st.ID)
		}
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
