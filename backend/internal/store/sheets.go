package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// SheetKey is a name as two spellings of it compare equal: its words, lowercased, without punctuation.
func SheetKey(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// keySheets gives every reference the key its name has. The migration that added the column could only lowercase
// ASCII and trim: a reference from before it ("Synth-Pop", "Die Ärzte") would never be found again.
func (s *Store) keySheets(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, name, key FROM sheets`)
		if err != nil {
			return err
		}
		wrong := map[string]string{}
		for rows.Next() {
			var id, name, key string
			if err := rows.Scan(&id, &name, &key); err != nil {
				_ = rows.Close()
				return err
			}
			if want := SheetKey(name); want != key {
				wrong[id] = want
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for id, key := range wrong {
			if _, err := tx.ExecContext(ctx, `UPDATE sheets SET key = ? WHERE id = ?`, key, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func scanSheet(rows *sql.Rows) (Sheet, error) {
	var sh Sheet
	var sources, aliases string
	var used, created int64
	if err := rows.Scan(&sh.ID, &sh.SongID, &sh.Kind, &sh.Name, &sh.Key, &aliases, &sh.Summary, &sh.Traits, &sh.Known,
		&sources, &sh.Lyrics, &sh.LyricsLanguage, &sh.LyricsSource, &sh.Saved, &sh.Songs, &used, &created); err != nil {
		return Sheet{}, err
	}
	sh.UsedAt, sh.CreatedAt = fromMillis(used), fromMillis(created)
	if err := json.Unmarshal([]byte(sources), &sh.Sources); err != nil {
		return Sheet{}, fmt.Errorf("sheet %s: sources: %w", sh.ID, err)
	}
	if sh.Sources == nil {
		sh.Sources = []Source{}
	}
	if err := json.Unmarshal([]byte(aliases), &sh.Aliases); err != nil {
		return Sheet{}, fmt.Errorf("sheet %s: aliases: %w", sh.ID, err)
	}
	return sh, nil
}

const sheetColumns = `sh.id, COALESCE(sh.song_id, ''), sh.kind, sh.name, sh.key, sh.aliases, sh.summary, sh.traits,
	sh.known, sh.sources, sh.lyrics, sh.lyrics_language, sh.lyrics_source, sh.saved,
	(SELECT COUNT(DISTINCT st.song_id) FROM styles st WHERE st.sheet_id = sh.id), sh.used_at, sh.created_at`

// AddSheet stores a reference; ID, CreatedAt and UsedAt are set here, and Key from the name when it is empty.
// SongID "" is one looked up for no song.
func (s *Store) AddSheet(ctx context.Context, sh Sheet) (Sheet, error) {
	sh.ID, sh.CreatedAt = newID(), s.stamp()
	sh.UsedAt, sh.Songs = sh.CreatedAt, 0
	if sh.Key == "" {
		sh.Key = SheetKey(sh.Name)
	}
	if sh.Sources == nil {
		sh.Sources = []Source{}
	}
	sources, err := json.Marshal(sh.Sources)
	if err != nil {
		return Sheet{}, err
	}
	aliases, err := json.Marshal(append([]string{}, sh.Aliases...))
	if err != nil {
		return Sheet{}, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if sh.SongID != "" {
			if err := s.touch(ctx, tx, sh.SongID); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO sheets (id, song_id, kind, name, key, aliases, summary, traits, known, sources, lyrics,
			                     lyrics_language, lyrics_source, saved, used_at, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sh.ID, nullable(sh.SongID), sh.Kind, sh.Name, sh.Key, string(aliases), sh.Summary, sh.Traits, sh.Known,
			string(sources), sh.Lyrics, sh.LyricsLanguage, sh.LyricsSource, sh.Saved, sh.UsedAt.UnixMilli(),
			sh.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return Sheet{}, err
	}
	return sh, nil
}

// Sheet is the reference of that id.
func (s *Store) Sheet(ctx context.Context, id string) (Sheet, error) {
	return one(ctx, s.db, scanSheet, `SELECT `+sheetColumns+` FROM sheets sh WHERE sh.id = ?`, id)
}

// FindSheet is the reference a name leads to: by its key or one of its aliases. ok is false when there is none.
// The one used last wins among several.
func (s *Store) FindSheet(ctx context.Context, key string) (Sheet, bool, error) {
	if key == "" {
		return Sheet{}, false, nil
	}
	found, err := collect(ctx, s.db, scanSheet,
		`SELECT `+sheetColumns+` FROM sheets sh
		 WHERE sh.key = ? OR EXISTS (SELECT 1 FROM json_each(sh.aliases) a WHERE a.value = ?)
		 ORDER BY sh.used_at DESC, sh.rowid DESC LIMIT 1`, key, key)
	if err != nil || len(found) == 0 {
		return Sheet{}, false, err
	}
	return found[0], true, nil
}

// AddSheetAlias lets another wording lead to the reference.
func (s *Store) AddSheetAlias(ctx context.Context, id, key string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		sh, err := one(ctx, tx, scanSheet, `SELECT `+sheetColumns+` FROM sheets sh WHERE sh.id = ?`, id)
		if err != nil {
			return err
		}
		if key == "" || key == sh.Key || slices.Contains(sh.Aliases, key) {
			return nil
		}
		aliases, err := json.Marshal(append(sh.Aliases, key))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE sheets SET aliases = ? WHERE id = ?`, string(aliases), id)
		return err
	})
}

// UseSheet notes that a song used the reference now.
func (s *Store) UseSheet(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sheets SET used_at = ? WHERE id = ?`, s.stamp().UnixMilli(), id)
	if err != nil {
		return err
	}
	return affected(res)
}

// RewriteSheet replaces what the reference says about the sound: kind, summary, traits, known and sources. Its
// name, key and words stay.
func (s *Store) RewriteSheet(ctx context.Context, sh Sheet) error {
	if sh.Sources == nil {
		sh.Sources = []Source{}
	}
	sources, err := json.Marshal(sh.Sources)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE sheets SET kind = ?, summary = ?, traits = ?, known = ?, sources = ? WHERE id = ?`,
		sh.Kind, sh.Summary, sh.Traits, sh.Known, string(sources), sh.ID)
	if err != nil {
		return err
	}
	return affected(res)
}

// RenameSheet gives the reference another name. What led to it by its old name still does.
func (s *Store) RenameSheet(ctx context.Context, id, name string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		sh, err := one(ctx, tx, scanSheet, `SELECT `+sheetColumns+` FROM sheets sh WHERE sh.id = ?`, id)
		if err != nil {
			return err
		}
		key := SheetKey(name)
		names := []string{}
		for _, a := range append(sh.Aliases, sh.Key) {
			if a != "" && a != key && !slices.Contains(names, a) {
				names = append(names, a)
			}
		}
		aliases, err := json.Marshal(names)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE sheets SET name = ?, key = ?, aliases = ? WHERE id = ?`,
			name, key, string(aliases), id)
		return err
	})
}

// SetSheetLyrics keeps the words of the song the reference is about, and the page they came from.
func (s *Store) SetSheetLyrics(ctx context.Context, id, lyrics, language, source string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sheets SET lyrics = ?, lyrics_language = ?, lyrics_source = ? WHERE id = ?`, lyrics, language, source, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// SaveSheet pins a reference to the start page (saved), or takes that back.
func (s *Store) SaveSheet(ctx context.Context, id string, saved bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sheets SET saved = ? WHERE id = ?`, saved, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// DeleteSheet forgets a reference. Styles written from it stay and no longer name it; its cards leave the threads.
func (s *Store) DeleteSheet(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE styles SET sheet_id = '' WHERE sheet_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM items WHERE kind = ? AND ref = ?`, ItemSheet, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM sheets WHERE id = ?`, id)
		if err != nil {
			return err
		}
		return affected(res)
	})
}

// Sheets lists every reference, the one used last first.
func (s *Store) Sheets(ctx context.Context) ([]Sheet, error) {
	return collect(ctx, s.db, scanSheet,
		`SELECT `+sheetColumns+` FROM sheets sh ORDER BY sh.used_at DESC, sh.rowid DESC`)
}

// SavedSheets lists the pinned references, the one used last first.
func (s *Store) SavedSheets(ctx context.Context) ([]Sheet, error) {
	return collect(ctx, s.db, scanSheet,
		`SELECT `+sheetColumns+` FROM sheets sh WHERE sh.saved = 1 ORDER BY sh.used_at DESC, sh.rowid DESC`)
}

// threadSheets lists the references the song's sheet cards name, in thread order, each once.
func (s *Store) threadSheets(ctx context.Context, songID string) ([]Sheet, error) {
	return collect(ctx, s.db, scanSheet,
		`SELECT `+sheetColumns+` FROM sheets sh
		 JOIN (SELECT ref, MIN(seq) AS seq FROM items WHERE song_id = ? AND kind = ? GROUP BY ref) i ON i.ref = sh.id
		 ORDER BY i.seq`, songID, ItemSheet)
}
