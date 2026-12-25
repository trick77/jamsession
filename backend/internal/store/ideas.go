package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ideasKept is how many sets stay: enough for a new set to know what was suggested lately.
const ideasKept = 12

// AddIdeas stores a new set of song ideas; Seq and CreatedAt are set here. Sets beyond the newest few are dropped.
func (s *Store) AddIdeas(ctx context.Context, texts []string) (Ideas, error) {
	if len(texts) == 0 {
		return Ideas{}, errors.New("store: a set of ideas needs at least one")
	}
	raw, err := json.Marshal(texts)
	if err != nil {
		return Ideas{}, err
	}
	set := Ideas{Texts: texts, CreatedAt: s.stamp()}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO ideas (texts, created_at) VALUES (?, ?)`,
			string(raw), set.CreatedAt.UnixMilli())
		if err != nil {
			return err
		}
		if set.Seq, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM ideas WHERE seq <= ?`, set.Seq-ideasKept)
		return err
	})
	if err != nil {
		return Ideas{}, err
	}
	return set, nil
}

// RecentIdeas lists the newest sets of song ideas, newest first, at most limit of them.
func (s *Store) RecentIdeas(ctx context.Context, limit int) ([]Ideas, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, texts, created_at FROM ideas ORDER BY seq DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Ideas{}
	for rows.Next() {
		var set Ideas
		var raw string
		var created int64
		if err := rows.Scan(&set.Seq, &raw, &created); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &set.Texts); err != nil {
			return nil, fmt.Errorf("ideas %d: %w", set.Seq, err)
		}
		set.CreatedAt = fromMillis(created)
		out = append(out, set)
	}
	return out, rows.Err()
}
