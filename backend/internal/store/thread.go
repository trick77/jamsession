package store

import (
	"context"
	"database/sql"
	"errors"
)

func scanItem(rows *sql.Rows) (Item, error) {
	var it Item
	var created int64
	err := rows.Scan(&it.ID, &it.SongID, &it.Seq, &it.Kind, &it.Text, &it.Ref, &it.Data, &created)
	it.CreatedAt = fromMillis(created)
	return it, err
}

const itemColumns = `id, song_id, seq, kind, text, ref, data, created_at`

// AddItem appends an entry to the song's thread; ID, Seq and CreatedAt are set here.
func (s *Store) AddItem(ctx context.Context, it Item) (Item, error) {
	it.ID, it.CreatedAt = newID(), s.stamp()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.touch(ctx, tx, it.SongID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM items WHERE song_id = ?`, it.SongID).Scan(&it.Seq); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO items (`+itemColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			it.ID, it.SongID, it.Seq, it.Kind, it.Text, it.Ref, it.Data, it.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return Item{}, err
	}
	return it, nil
}

// SetItemText replaces what an entry says, for an answer that grows while it is written.
func (s *Store) SetItemText(ctx context.Context, id, text string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE items SET text = ? WHERE id = ?`, text, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// Items lists the song's thread in order.
func (s *Store) Items(ctx context.Context, songID string) ([]Item, error) {
	return collect(ctx, s.db, scanItem, `SELECT `+itemColumns+` FROM items WHERE song_id = ? ORDER BY seq`, songID)
}

func scanRecording(rows *sql.Rows) (Recording, error) {
	var r Recording
	var created, finished int64
	err := rows.Scan(&r.ID, &r.SongID, &r.LyricsID, &r.StyleID, &r.Status, &r.Error, &created, &finished)
	r.CreatedAt, r.FinishedAt = fromMillis(created), fromMillis(finished)
	r.Takes = []Take{}
	return r, err
}

const recordingColumns = `id, song_id, lyrics_id, style_id, status, error, created_at, finished_at`

func scanTake(rows *sql.Rows) (Take, error) {
	var t Take
	var created int64
	err := rows.Scan(&t.ID, &t.RecordingID, &t.SongID, &t.Seed, &t.WorkerRef, &t.Status, &t.Stage, &t.Fraction, &t.Plan,
		&t.Seconds, &t.Rating, &t.Reason, &t.Audio, &t.Error, &created)
	t.CreatedAt = fromMillis(created)
	t.HasAudio = t.Audio != ""
	return t, err
}

const takeColumns = `id, recording_id, song_id, seed, worker_ref, status, stage, fraction, plan, seconds, rating, reason,
	audio, error, created_at`

// AddRecording queues a recording of the song from those versions, with one take per seed.
func (s *Store) AddRecording(ctx context.Context, songID, lyricsID, styleID string, seeds []int64) (Recording, error) {
	r := Recording{ID: newID(), SongID: songID, LyricsID: lyricsID, StyleID: styleID, Status: RecordingQueued,
		CreatedAt: s.stamp(), Takes: []Take{}}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.touch(ctx, tx, songID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO recordings (id, song_id, lyrics_id, style_id, created_at) VALUES (?, ?, ?, ?, ?)`,
			r.ID, r.SongID, r.LyricsID, r.StyleID, r.CreatedAt.UnixMilli())
		if err != nil {
			return err
		}
		for _, seed := range seeds {
			t := Take{ID: newID(), RecordingID: r.ID, SongID: songID, Seed: seed, Status: TakeQueued, CreatedAt: r.CreatedAt}
			_, err := tx.ExecContext(ctx, `INSERT INTO takes (id, recording_id, song_id, seed, created_at) VALUES (?, ?, ?, ?, ?)`,
				t.ID, t.RecordingID, t.SongID, t.Seed, t.CreatedAt.UnixMilli())
			if err != nil {
				return err
			}
			r.Takes = append(r.Takes, t)
		}
		return nil
	})
	if err != nil {
		return Recording{}, err
	}
	return r, nil
}

// withTakes fills in the takes of each recording, in the order they were made.
func (s *Store) withTakes(ctx context.Context, q querier, recs []Recording) ([]Recording, error) {
	for i := range recs {
		takes, err := collect(ctx, q, scanTake, `SELECT `+takeColumns+` FROM takes WHERE recording_id = ? ORDER BY created_at, rowid`, recs[i].ID)
		if err != nil {
			return nil, err
		}
		recs[i].Takes = takes
	}
	return recs, nil
}

// Recording is the recording of that id with its takes.
func (s *Store) Recording(ctx context.Context, id string) (Recording, error) {
	var rec Recording
	// One transaction: a song deleted between the two reads would otherwise look like a recording without takes.
	err := s.tx(ctx, func(tx *sql.Tx) error {
		recs, err := collect(ctx, tx, scanRecording, `SELECT `+recordingColumns+` FROM recordings WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if len(recs) == 0 {
			return ErrNotFound
		}
		if recs, err = s.withTakes(ctx, tx, recs); err != nil {
			return err
		}
		rec = recs[0]
		return nil
	})
	if err != nil {
		return Recording{}, err
	}
	return rec, nil
}

// ClaimRecording takes the oldest queued recording and marks it running; false when none waits.
func (s *Store) ClaimRecording(ctx context.Context) (Recording, bool, error) {
	var id string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT id FROM recordings WHERE status = ? ORDER BY created_at, rowid LIMIT 1`, RecordingQueued).Scan(&id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE recordings SET status = ? WHERE id = ?`, RecordingRunning, id)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Recording{}, false, nil
	}
	if err != nil {
		return Recording{}, false, err
	}
	r, err := s.Recording(ctx, id)
	return r, err == nil, err
}

// RunningRecordings lists the recordings marked running, oldest first: after a restart, those to pick up again.
func (s *Store) RunningRecordings(ctx context.Context) ([]Recording, error) {
	recs, err := collect(ctx, s.db, scanRecording,
		`SELECT `+recordingColumns+` FROM recordings WHERE status = ? ORDER BY created_at, rowid`, RecordingRunning)
	if err != nil {
		return nil, err
	}
	return s.withTakes(ctx, s.db, recs)
}

// QueuedBefore counts the recordings that wait ahead of the one of that id.
func (s *Store) QueuedBefore(ctx context.Context, id string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM recordings r, recordings me WHERE me.id = ? AND r.id <> me.id
		 AND r.status IN (?, ?) AND (r.created_at, r.rowid) < (me.created_at, me.rowid)`,
		id, RecordingQueued, RecordingRunning).Scan(&n)
	return n, err
}

// OpenRecordings counts the recordings queued or running.
func (s *Store) OpenRecordings(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recordings WHERE status IN (?, ?)`,
		RecordingQueued, RecordingRunning).Scan(&n)
	return n, err
}

// FinishRecording ends a recording as done, failed or cancelled. A recording already ended stays as it is: a
// cancel must not be overwritten by the job that notices it.
func (s *Store) FinishRecording(ctx context.Context, id, status, errText string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE recordings SET status = ?, error = ?, finished_at = ? WHERE id = ? AND status IN (?, ?)`,
		status, errText, s.stamp().UnixMilli(), id, RecordingQueued, RecordingRunning)
	return err
}

// CancelRecordings cancels the song's queued and running recordings and returns them as they were, so the caller
// can stop their takes at the worker.
func (s *Store) CancelRecordings(ctx context.Context, songID string) ([]Recording, error) {
	var recs []Recording
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		recs, err = collect(ctx, tx, scanRecording,
			`SELECT `+recordingColumns+` FROM recordings WHERE song_id = ? AND status IN (?, ?) ORDER BY created_at, rowid`,
			songID, RecordingQueued, RecordingRunning)
		if err != nil {
			return err
		}
		if recs, err = s.withTakes(ctx, tx, recs); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE recordings SET status = ?, finished_at = ? WHERE song_id = ? AND status IN (?, ?)`,
			RecordingCancelled, s.stamp().UnixMilli(), songID, RecordingQueued, RecordingRunning)
		return err
	})
	return recs, err
}

// Take is the take of that id.
func (s *Store) Take(ctx context.Context, id string) (Take, error) {
	return one(ctx, s.db, scanTake, `SELECT `+takeColumns+` FROM takes WHERE id = ?`, id)
}

// UpdateTake stores what the worker reported about a take: everything but its id, recording, song, seed and rating.
func (s *Store) UpdateTake(ctx context.Context, t Take) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE takes SET worker_ref = ?, status = ?, stage = ?, fraction = ?, plan = ?, seconds = ?, reason = ?, audio = ?,
		 error = ? WHERE id = ?`,
		t.WorkerRef, t.Status, t.Stage, t.Fraction, t.Plan, t.Seconds, t.Reason, t.Audio, t.Error, t.ID)
	if err != nil {
		return err
	}
	return affected(res)
}

// SetSeed stores the seed the worker drew for a take that was queued without one.
func (s *Store) SetSeed(ctx context.Context, takeID string, seed int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE takes SET seed = ? WHERE id = ?`, seed, takeID)
	if err != nil {
		return err
	}
	return affected(res)
}

// RateTake keeps (1), drops (-1) or unrates (0) a take.
func (s *Store) RateTake(ctx context.Context, takeID string, rating int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE takes SET rating = ? WHERE id = ?`, rating, takeID)
	if err != nil {
		return err
	}
	return affected(res)
}

// AudioFiles lists the audio file names of the song's takes, for removal with the song.
func (s *Store) AudioFiles(ctx context.Context, songID string) ([]string, error) {
	return collect(ctx, s.db, func(rows *sql.Rows) (string, error) {
		var name string
		err := rows.Scan(&name)
		return name, err
	}, `SELECT audio FROM takes WHERE song_id = ? AND audio <> ''`, songID)
}

// Thread is the song with everything its page shows.
func (s *Store) Thread(ctx context.Context, songID string) (Thread, error) {
	var th Thread
	var err error
	if th.Song, err = s.Song(ctx, songID); err != nil {
		return Thread{}, err
	}
	if th.Items, err = s.Items(ctx, songID); err != nil {
		return Thread{}, err
	}
	if th.Lyrics, err = collect(ctx, s.db, scanLyrics,
		`SELECT `+lyricsColumns+` FROM lyrics WHERE song_id = ? ORDER BY created_at, rowid`, songID); err != nil {
		return Thread{}, err
	}
	if th.Styles, err = collect(ctx, s.db, scanStyle,
		`SELECT `+styleColumns+` FROM styles WHERE song_id = ? ORDER BY created_at, rowid`, songID); err != nil {
		return Thread{}, err
	}
	recs, err := collect(ctx, s.db, scanRecording,
		`SELECT `+recordingColumns+` FROM recordings WHERE song_id = ? ORDER BY created_at, rowid`, songID)
	if err != nil {
		return Thread{}, err
	}
	if th.Recordings, err = s.withTakes(ctx, s.db, recs); err != nil {
		return Thread{}, err
	}
	if th.Covers, err = collect(ctx, s.db, scanCover,
		`SELECT `+coverColumns+` FROM covers WHERE song_id = ? ORDER BY created_at, rowid`, songID); err != nil {
		return Thread{}, err
	}
	if th.Sheets, err = s.threadSheets(ctx, songID); err != nil {
		return Thread{}, err
	}
	if th.Exclusions, err = s.Exclusions(ctx, songID); err != nil {
		return Thread{}, err
	}
	return th, nil
}
