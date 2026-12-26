package store

import (
	"context"
	"database/sql"
)

func scanTune(rows *sql.Rows) (Tune, error) {
	var t Tune
	var created int64
	err := rows.Scan(&t.ID, &t.SongID, &t.Name, &t.Status, &t.File, &t.Score, &t.BPM, &t.Keyscale, &t.Beats, &t.Seconds,
		&t.Octaves, &t.Error, &created)
	t.CreatedAt = fromMillis(created)
	t.HasScore = t.Score != ""
	return t, err
}

const tuneColumns = `id, song_id, name, status, file, score, bpm, keyscale, beats, seconds, octaves, error, created_at`

// AddTune stores a recording dropped on the song, to be listened to. Only ID, SongID, Name and File are taken from
// t: the rest is what the listening finds out. The caller draws the ID (NewID) and writes the file under it first,
// so that no row ever waits for audio that is not there; an empty ID is drawn here. It does not become the current
// one: FinishTune or UseTune does that.
func (s *Store) AddTune(ctx context.Context, t Tune) (Tune, error) {
	t = Tune{ID: t.ID, SongID: t.SongID, Name: t.Name, File: t.File, Status: TuneListening, CreatedAt: s.stamp()}
	if t.ID == "" {
		t.ID = newID()
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.touch(ctx, tx, t.SongID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO tunes (id, song_id, name, status, file, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			t.ID, t.SongID, t.Name, t.Status, t.File, t.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return Tune{}, err
	}
	return t, nil
}

// Tune is the tune of that id.
func (s *Store) Tune(ctx context.Context, id string) (Tune, error) {
	return one(ctx, s.db, scanTune, `SELECT `+tuneColumns+` FROM tunes WHERE id = ?`, id)
}

// Tunes lists the song's tunes in the order they were dropped.
func (s *Store) Tunes(ctx context.Context, songID string) ([]Tune, error) {
	return collect(ctx, s.db, scanTune, `SELECT `+tuneColumns+` FROM tunes WHERE song_id = ? ORDER BY created_at, rowid`, songID)
}

// ListeningTunes lists every song's tunes still to be listened to, oldest first. The listening is not marked as
// begun: after a restart the same list says what to listen to again.
func (s *Store) ListeningTunes(ctx context.Context) ([]Tune, error) {
	return collect(ctx, s.db, scanTune, `SELECT `+tuneColumns+` FROM tunes WHERE status = ? ORDER BY created_at, rowid`, TuneListening)
}

// FinishTune stores what the listening found (score, bpm, keyscale, beats, seconds), marks the tune ready and
// forgets its file, which the caller then removes. It becomes the song's current tune, also in the place of another:
// dropping it was the person's own act. The recordings that waited for it can be claimed. A tune no longer listened
// to, one cancelled meanwhile for instance, stays as it is: ErrNotFound, like an unknown id.
func (s *Store) FinishTune(ctx context.Context, t Tune) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE tunes SET status = ?, file = '', score = ?, bpm = ?, keyscale = ?, beats = ?, seconds = ?
			 WHERE id = ? AND status = ?`,
			TuneReady, t.Score, t.BPM, t.Keyscale, t.Beats, t.Seconds, t.ID, TuneListening)
		if err != nil {
			return err
		}
		if err := affected(res); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE songs SET tune_id = ?1, updated_at = ?2
			 WHERE id = (SELECT song_id FROM tunes WHERE id = ?1)`, t.ID, s.stamp().UnixMilli())
		return err
	})
}

// FailTune ends the listening without a score and forgets the tune's file, which the caller then removes. The
// recordings that waited for it follow the song's current tune instead, or none when it has none, and can be claimed.
// ErrNotFound as in FinishTune.
func (s *Store) FailTune(ctx context.Context, id, errText string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return endTune(ctx, tx, id, TuneFailed, errText) })
}

// endTune ends a listening without a score, as failed or cancelled.
func endTune(ctx context.Context, tx *sql.Tx, id, status, errText string) error {
	res, err := tx.ExecContext(ctx, `UPDATE tunes SET status = ?, file = '', error = ? WHERE id = ? AND status = ?`,
		status, errText, id, TuneListening)
	if err != nil {
		return err
	}
	if err := affected(res); err != nil {
		return err
	}
	// Whatever its status: no recording of a tune still listened to can have started. The song may have got a tune
	// since they were queued, from an older drop that was heard meanwhile.
	_, err = tx.ExecContext(ctx,
		`UPDATE recordings SET tune_id = (SELECT tune_id FROM songs WHERE id = recordings.song_id) WHERE tune_id = ?`, id)
	return err
}

// CancelTunes ends the song's tunes still listened to as cancelled, only the one named by tuneID unless that is
// empty, and returns them as they were, so the caller can stop the one being listened to and remove the files. None
// is no error. Their recordings can be claimed, as after FailTune.
func (s *Store) CancelTunes(ctx context.Context, songID, tuneID string) ([]Tune, error) {
	var tunes []Tune
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		tunes, err = collect(ctx, tx, scanTune,
			`SELECT `+tuneColumns+` FROM tunes WHERE song_id = ?1 AND status = ?2 AND ?3 IN ('', id) ORDER BY created_at, rowid`,
			songID, TuneListening, tuneID)
		if err != nil {
			return err
		}
		for _, t := range tunes {
			if err := endTune(ctx, tx, t.ID, TuneCancelled, ""); err != nil {
				return err
			}
		}
		return nil
	})
	return tunes, err
}

// SetTuneOctaves moves the sung line of the song's tune by whole octaves, -2 to 2, for the recordings that start
// from now on. ErrNotFound when the tune is not the song's.
func (s *Store) SetTuneOctaves(ctx context.Context, songID, tuneID string, octaves int) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE tunes SET octaves = ? WHERE id = ? AND song_id = ?`, octaves, tuneID, songID)
		if err != nil {
			return err
		}
		if err := affected(res); err != nil {
			return err
		}
		return s.touch(ctx, tx, songID)
	})
}

// UseTune makes a tune the song's current one. Only one that is ready: nothing can follow any other, so the rest
// is ErrNotFound too. Recordings already queued keep the tune they were queued with.
func (s *Store) UseTune(ctx context.Context, songID, tuneID string) error {
	return s.use(ctx, useTune, songID, tuneID)
}

// UseNoTune takes the current tune off the song; its card stays, and UseTune brings it back. A song without one
// stays as it is.
func (s *Store) UseNoTune(ctx context.Context, songID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE songs SET tune_id = '', updated_at = ? WHERE id = ?`, s.stamp().UnixMilli(), songID)
	if err != nil {
		return err
	}
	return affected(res)
}

// TuneFiles lists the file names of the song's tunes still listened to, for removal with the song.
func (s *Store) TuneFiles(ctx context.Context, songID string) ([]string, error) {
	return collect(ctx, s.db, func(rows *sql.Rows) (string, error) {
		var name string
		err := rows.Scan(&name)
		return name, err
	}, `SELECT file FROM tunes WHERE song_id = ? AND file <> ''`, songID)
}
