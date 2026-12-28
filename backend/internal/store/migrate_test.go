package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/trick77/ship/kit/migrate"
	"github.com/trick77/ship/kit/sqlitex"
)

// A database of the first release, with a thread in it, comes through the second migration: the rebuilt items table
// holds every entry in order, and the rows the new columns were added to read with their defaults.
func TestOpen_FromFirstRelease(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", sqlitex.DSN(filepath.Join(dir, "app.db"), "_txlock=immediate"))
	check(t, err)
	t.Cleanup(func() { _ = db.Close() })
	first, err := migrations.ReadFile("migrations/0001_init.sql")
	check(t, err)
	applied, err := migrate.Up(ctx, db, fstest.MapFS{"0001_init.sql": {Data: first}}, migrate.Options{Dialect: migrate.SQLite})
	if err != nil || len(applied) != 1 {
		t.Fatalf("the first migration alone: %v, %v", applied, err)
	}

	kinds := []string{ItemUser, ItemAssistant, ItemNames, ItemLyrics, ItemStyle, ItemRecording, ItemNote}
	for _, stmt := range []string{
		`INSERT INTO artists (id, name, created_at) VALUES ('a1', 'Nachtzug', 1000)`,
		`INSERT INTO songs (id, artist_id, title, lyrics_id, style_id, created_at, updated_at) VALUES ('s1', 'a1', 'Chur', 'l1', 'st1', 1000, 2000)`,
		`INSERT INTO songs (id, created_at, updated_at) VALUES ('s2', 1000, 1000)`,
		`INSERT INTO lyrics (id, song_id, body, created_at) VALUES ('l1', 's1', 'Eins', 1000)`,
		`INSERT INTO styles (id, song_id, summary, caption, bpm, created_at) VALUES ('st1', 's1', 'warm', 'warm folk', 84, 1000)`,
		`INSERT INTO items (id, song_id, seq, kind, text, created_at) VALUES ('other', 's2', 1, 'user', 'anderes', 1000)`,
	} {
		_, err := db.ExecContext(ctx, stmt)
		check(t, err)
	}
	// Written last entry first, so the order read back is by seq and not the order of the rows.
	for i := len(kinds) - 1; i >= 0; i-- {
		_, err := db.ExecContext(ctx, `INSERT INTO items (id, song_id, seq, kind, text, ref, data, created_at) VALUES (?, 's1', ?, ?, ?, ?, ?, ?)`,
			"i-"+kinds[i], i+1, kinds[i], "text "+kinds[i], "ref "+kinds[i], `{"k":"`+kinds[i]+`"}`, 3000+i)
		check(t, err)
	}
	check(t, db.Close())

	s, err := Open(ctx, dir)
	check(t, err)
	t.Cleanup(func() { _ = s.Close() })
	clock(s)

	items := must[[]Item](t)(s.Items(ctx, "s1"))
	if len(items) != len(kinds) {
		t.Fatalf("items: %d, want %d: %#v", len(items), len(kinds), items)
	}
	for i, it := range items {
		want := Item{ID: "i-" + kinds[i], SongID: "s1", Seq: i + 1, Kind: kinds[i], Text: "text " + kinds[i], Ref: "ref " + kinds[i],
			Data: `{"k":"` + kinds[i] + `"}`, CreatedAt: fromMillis(int64(3000 + i))}
		if it != want {
			t.Errorf("item %d: got %#v, want %#v", i+1, it, want)
		}
	}
	if rest := must[[]Item](t)(s.Items(ctx, "s2")); len(rest) != 1 || rest[0].ID != "other" {
		t.Errorf("the other song's items: %#v", rest)
	}

	th := must[Thread](t)(s.Thread(ctx, "s1"))
	if sg := th.Song; sg.Artist != "Nachtzug" || sg.Title != "Chur" || sg.LyricsID != "l1" || sg.StyleID != "st1" || sg.CoverID != "" ||
		sg.TuneID != "" || sg.AlbumID != "" || sg.Album != "" || sg.Track != 0 || sg.Hue != -1 {
		t.Errorf("song: %#v, want its old values, no cover, no album, no colour", sg)
	}
	if len(th.Styles) != 1 || th.Styles[0].SheetID != "" || th.Styles[0].BPM != 84 || len(th.Lyrics) != 1 {
		t.Errorf("versions: %#v %#v", th.Styles, th.Lyrics)
	}
	if a := must[Artist](t)(s.Artist(ctx, "a1")); a.Name != "Nachtzug" || a.Hue != -1 || a.Sound != "" || !a.UpdatedAt.IsZero() {
		t.Errorf("artist: %#v, want the name alone, no colour, never updated", a)
	}

	// The rebuilt table goes on as the old one did: the next entry follows, the new kinds are let in, an unknown
	// kind and a second entry at one place are not, and the entries still go with their song.
	next := must[Item](t)(s.AddItem(ctx, Item{SongID: "s1", Kind: ItemCover, Ref: "c1"}))
	sheet := must[Item](t)(s.AddItem(ctx, Item{SongID: "s1", Kind: ItemSheet, Ref: "sh1"}))
	tune := must[Item](t)(s.AddItem(ctx, Item{SongID: "s1", Kind: ItemTune, Ref: "t1"}))
	if next.Seq != len(kinds)+1 || sheet.Seq != len(kinds)+2 || tune.Seq != len(kinds)+3 {
		t.Errorf("seq after the migration: %d, %d, %d, want %d and up", next.Seq, sheet.Seq, tune.Seq, len(kinds)+1)
	}
	if _, err := s.AddItem(ctx, Item{SongID: "s1", Kind: "poster"}); err == nil {
		t.Error("AddItem with an unknown kind: no error")
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO items (id, song_id, seq, kind, created_at) VALUES ('dup', 's1', 1, 'user', 1)`); err == nil {
		t.Error("a second item at seq 1: no error")
	}
	var broken int
	check(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&broken))
	if broken != 0 {
		t.Errorf("foreign keys: %d rows point nowhere after the migration", broken)
	}
	check(t, s.DeleteSong(ctx, "s1"))
	var left int
	check(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`).Scan(&left))
	if left != 1 {
		t.Errorf("items after deleting the song: %d, want the other song's one", left)
	}
}

// A fresh database lets the new kinds in as well.
func TestItemKinds(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, ""))
	for i, kind := range []string{ItemUser, ItemAssistant, ItemNames, ItemLyrics, ItemStyle, ItemRecording, ItemNote, ItemCover, ItemSheet, ItemTune} {
		if it := must[Item](t)(s.AddItem(ctx, Item{SongID: song.ID, Kind: kind})); it.Seq != i+1 || it.Kind != kind {
			t.Errorf("AddItem %s: %#v", kind, it)
		}
	}
	if _, err := s.AddItem(ctx, Item{SongID: song.ID, Kind: "poster"}); err == nil {
		t.Error("AddItem with an unknown kind: no error")
	}
}
