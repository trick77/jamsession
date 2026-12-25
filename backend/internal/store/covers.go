package store

import (
	"context"
	"database/sql"
	"errors"
)

func scanCover(rows *sql.Rows) (Cover, error) {
	var c Cover
	var created int64
	err := rows.Scan(&c.ID, &c.SongID, &c.BaseID, &c.Summary, &c.Prompt, &c.Lettering, &c.Read, &c.Model, &c.Status,
		&c.File, &c.Hue, &c.CostNanoUSD, &c.Error, &created)
	c.CreatedAt = fromMillis(created)
	c.HasImage = c.File != ""
	return c, err
}

const coverColumns = `id, song_id, base_id, summary, prompt, lettering, read, model, status, file, hue, cost_nano_usd,
	error, created_at`

// AddCover queues a new version of the song's picture; ID, CreatedAt and Status are set here. Only what asks for
// the picture is taken from c (base, summary, prompt, lettering, model): the rest is what making it finds out, and
// a zero Hue would read as a colour. It does not become the current one: UseCover does that.
func (s *Store) AddCover(ctx context.Context, c Cover) (Cover, error) {
	c = Cover{ID: newID(), SongID: c.SongID, BaseID: c.BaseID, Summary: c.Summary, Prompt: c.Prompt,
		Lettering: c.Lettering, Model: c.Model, Status: CoverQueued, Hue: -1, CreatedAt: s.stamp()}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.touch(ctx, tx, c.SongID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO covers (id, song_id, base_id, summary, prompt, lettering, model, status, hue, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID, c.SongID, c.BaseID, c.Summary, c.Prompt, c.Lettering, c.Model, c.Status, c.Hue, c.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return Cover{}, err
	}
	return c, nil
}

// Cover is the cover of that id.
func (s *Store) Cover(ctx context.Context, id string) (Cover, error) {
	return one(ctx, s.db, scanCover, `SELECT `+coverColumns+` FROM covers WHERE id = ?`, id)
}

// ClaimCover takes the oldest queued cover and marks it running; false when none waits.
func (s *Store) ClaimCover(ctx context.Context) (Cover, bool, error) {
	var c Cover
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM covers WHERE status = ? ORDER BY created_at, rowid LIMIT 1`, CoverQueued).Scan(&id)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE covers SET status = ? WHERE id = ?`, CoverRunning, id); err != nil {
			return err
		}
		c, err = one(ctx, tx, scanCover, `SELECT `+coverColumns+` FROM covers WHERE id = ?`, id)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Cover{}, false, nil
	}
	if err != nil {
		return Cover{}, false, err
	}
	return c, true, nil
}

// RequeueCovers puts the covers marked running back in the queue. Called once at start: nothing outlives the
// process that was making a picture, so after a restart running means lost.
func (s *Store) RequeueCovers(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE covers SET status = ? WHERE status = ?`, CoverQueued, CoverRunning)
	return err
}

// UpdateCover stores what making the picture found: status, file, read, hue, model, cost and error. A cover
// cancelled meanwhile stays cancelled and the update is ErrNotFound, like an unknown id: the job that notices the
// cancel late must not bring the cover back.
func (s *Store) UpdateCover(ctx context.Context, c Cover) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE covers SET status = ?, file = ?, read = ?, hue = ?, model = ?, cost_nano_usd = ?, error = ?
		 WHERE id = ? AND status <> ?`,
		c.Status, c.File, c.Read, c.Hue, c.Model, c.CostNanoUSD, c.Error, c.ID, CoverCancelled)
	if err != nil {
		return err
	}
	return affected(res)
}

// CancelCovers cancels the song's queued and running covers and returns them as they were, so the caller can tell
// which of them a job is working on.
func (s *Store) CancelCovers(ctx context.Context, songID string) ([]Cover, error) {
	var covers []Cover
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		covers, err = collect(ctx, tx, scanCover,
			`SELECT `+coverColumns+` FROM covers WHERE song_id = ? AND status IN (?, ?) ORDER BY created_at, rowid`,
			songID, CoverQueued, CoverRunning)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE covers SET status = ? WHERE song_id = ? AND status IN (?, ?)`,
			CoverCancelled, songID, CoverQueued, CoverRunning)
		return err
	})
	return covers, err
}

// CoverFiles lists the file names of the song's covers, for removal with the song.
func (s *Store) CoverFiles(ctx context.Context, songID string) ([]string, error) {
	return collect(ctx, s.db, func(rows *sql.Rows) (string, error) {
		var name string
		err := rows.Scan(&name)
		return name, err
	}, `SELECT file FROM covers WHERE song_id = ? AND file <> ''`, songID)
}
