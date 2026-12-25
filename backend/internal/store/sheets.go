package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

func scanSheet(rows *sql.Rows) (Sheet, error) {
	var sh Sheet
	var sources string
	var created int64
	if err := rows.Scan(&sh.ID, &sh.SongID, &sh.Name, &sh.Summary, &sh.Traits, &sources, &sh.Saved, &created); err != nil {
		return Sheet{}, err
	}
	sh.CreatedAt = fromMillis(created)
	if err := json.Unmarshal([]byte(sources), &sh.Sources); err != nil {
		return Sheet{}, fmt.Errorf("sheet %s: sources: %w", sh.ID, err)
	}
	if sh.Sources == nil {
		sh.Sources = []Source{}
	}
	return sh, nil
}

const sheetColumns = `sh.id, COALESCE(sh.song_id, ''), sh.name, sh.summary, sh.traits, sh.sources, sh.saved, sh.created_at`

// AddSheet stores a style sheet; ID and CreatedAt are set here. SongID "" is a sheet looked up for no song.
func (s *Store) AddSheet(ctx context.Context, sh Sheet) (Sheet, error) {
	sh.ID, sh.CreatedAt = newID(), s.stamp()
	if sh.Sources == nil {
		sh.Sources = []Source{}
	}
	sources, err := json.Marshal(sh.Sources)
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
			`INSERT INTO sheets (id, song_id, name, summary, traits, sources, saved, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			sh.ID, nullable(sh.SongID), sh.Name, sh.Summary, sh.Traits, string(sources), sh.Saved, sh.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return Sheet{}, err
	}
	return sh, nil
}

// Sheet is the style sheet of that id.
func (s *Store) Sheet(ctx context.Context, id string) (Sheet, error) {
	return one(ctx, s.db, scanSheet, `SELECT `+sheetColumns+` FROM sheets sh WHERE sh.id = ?`, id)
}

// SaveSheet keeps a sheet beyond its song and offers it to every other (saved), or takes that back.
func (s *Store) SaveSheet(ctx context.Context, id string, saved bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sheets SET saved = ? WHERE id = ?`, saved, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// SavedSheets lists the saved sheets, newest first.
func (s *Store) SavedSheets(ctx context.Context) ([]Sheet, error) {
	return collect(ctx, s.db, scanSheet,
		`SELECT `+sheetColumns+` FROM sheets sh WHERE sh.saved = 1 ORDER BY sh.created_at DESC, sh.rowid DESC`)
}

// threadSheets lists the sheets the song's sheet cards name, in thread order, each once. A card whose sheet is gone
// (it was another song's, deleted with it) yields none.
func (s *Store) threadSheets(ctx context.Context, songID string) ([]Sheet, error) {
	return collect(ctx, s.db, scanSheet,
		`SELECT `+sheetColumns+` FROM sheets sh
		 JOIN (SELECT ref, MIN(seq) AS seq FROM items WHERE song_id = ? AND kind = ? GROUP BY ref) i ON i.ref = sh.id
		 ORDER BY i.seq`, songID, ItemSheet)
}
