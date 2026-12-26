package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	err := rows.Scan(&r.ID, &r.SongID, &r.LyricsID, &r.StyleID, &r.Status, &r.Error, &created, &finished,
		&r.SourceTakeID, &r.KeepSeconds, &r.Model, &r.Led, &r.TuneID, &r.TuneOctaves)
	r.CreatedAt, r.FinishedAt = fromMillis(created), fromMillis(finished)
	r.Takes = []Take{}
	return r, err
}

const recordingColumns = `id, song_id, lyrics_id, style_id, status, error, created_at, finished_at, source_take_id,
	keep_seconds, model, led, tune_id, tune_octaves`

func scanTake(rows *sql.Rows) (Take, error) {
	var t Take
	var created int64
	var lines string
	err := rows.Scan(&t.ID, &t.RecordingID, &t.SongID, &t.Seed, &t.WorkerRef, &t.Status, &t.Stage, &t.Fraction, &t.Plan,
		&t.Seconds, &t.Rating, &t.Reason, &t.Align, &lines, &t.Fidelity, &t.Extra, &t.Audio, &t.Error, &created)
	if err != nil {
		return t, err
	}
	t.CreatedAt = fromMillis(created)
	t.HasAudio = t.Audio != ""
	if lines != "" {
		if err := json.Unmarshal([]byte(lines), &t.Lines); err != nil {
			return t, fmt.Errorf("take %s: lines: %w", t.ID, err)
		}
	}
	if t.Lines == nil {
		t.Lines = []Line{}
	}
	return t, nil
}

const takeColumns = `id, recording_id, song_id, seed, worker_ref, status, stage, fraction, plan, seconds, rating, reason,
	align, lines, fidelity, extra, audio, error, created_at`

// AddRecording queues a recording of the song from those versions, with one take per seed. It follows the song's
// current tune; a song without one, the tune dropped last that is still listened to, and then it waits for that
// (ClaimRecording).
func (s *Store) AddRecording(ctx context.Context, songID, lyricsID, styleID string, seeds []int64) (Recording, error) {
	return s.addRecording(ctx, Recording{SongID: songID, LyricsID: lyricsID, StyleID: styleID}, seeds)
}

// AddRetake queues a recording "from here on": its takes keep keepSeconds of the source take's beginning and record
// the rest again, after the tune the source take followed, if any. ErrNotFound when the source take is not one of
// the song's.
func (s *Store) AddRetake(ctx context.Context, songID, lyricsID, styleID, sourceTakeID string, keepSeconds float64, seeds []int64) (Recording, error) {
	return s.addRecording(ctx, Recording{SongID: songID, LyricsID: lyricsID, StyleID: styleID, SourceTakeID: sourceTakeID,
		KeepSeconds: keepSeconds}, seeds)
}

func (s *Store) addRecording(ctx context.Context, r Recording, seeds []int64) (Recording, error) {
	songID := r.SongID
	r.ID, r.Status, r.CreatedAt, r.Takes = newID(), RecordingQueued, s.stamp(), []Take{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.touch(ctx, tx, songID); err != nil {
			return err
		}
		// Read in the same transaction: a tune that ends meanwhile has the recording follow it or lets go of it.
		var tune *sql.Row
		if r.SourceTakeID != "" {
			tune = tx.QueryRowContext(ctx,
				`SELECT r.tune_id, r.tune_octaves FROM takes t JOIN recordings r ON r.id = t.recording_id WHERE t.id = ? AND t.song_id = ?`,
				r.SourceTakeID, songID)
		} else {
			tune = tx.QueryRowContext(ctx,
				`SELECT CASE WHEN s.tune_id <> '' THEN s.tune_id ELSE COALESCE(
				 (SELECT id FROM tunes WHERE song_id = s.id AND status = ? ORDER BY created_at DESC, rowid DESC LIMIT 1), '') END, 0
				 FROM songs s WHERE s.id = ?`, TuneListening, songID)
		}
		err := tune.Scan(&r.TuneID, &r.TuneOctaves)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO recordings (id, song_id, lyrics_id, style_id, created_at, source_take_id, keep_seconds, tune_id,
			 tune_octaves) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.SongID, r.LyricsID, r.StyleID, r.CreatedAt.UnixMilli(), r.SourceTakeID, r.KeepSeconds, r.TuneID,
			r.TuneOctaves)
		if err != nil {
			return err
		}
		for _, seed := range seeds {
			// As the row reads back: no lines, shares unknown.
			t := Take{ID: newID(), RecordingID: r.ID, SongID: songID, Seed: seed, Status: TakeQueued, Lines: []Line{},
				Fidelity: -1, Extra: -1, CreatedAt: r.CreatedAt}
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

// ClaimRecording takes the oldest queued recording and marks it running; false when none can start. One whose tune
// is still listened to is passed over, younger ones go first: FinishTune, FailTune and CancelTunes free it, and the
// caller has to claim again after them.
func (s *Store) ClaimRecording(ctx context.Context) (Recording, bool, error) {
	var id string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM recordings r WHERE status = ?
			 AND NOT EXISTS (SELECT 1 FROM tunes t WHERE t.id = r.tune_id AND t.status = ?)
			 ORDER BY created_at, rowid LIMIT 1`, RecordingQueued, TuneListening).Scan(&id)
		if err != nil {
			return err
		}
		// Where the sung line lies is settled now, for every request of the recording. A retake has it from its take.
		_, err = tx.ExecContext(ctx,
			`UPDATE recordings SET status = ?, tune_octaves = CASE WHEN source_take_id <> '' THEN tune_octaves
			 ELSE COALESCE((SELECT octaves FROM tunes t WHERE t.id = recordings.tune_id), 0) END WHERE id = ?`, RecordingRunning, id)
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

// SetRecordingModel stores the music model that records the recording's takes.
func (s *Store) SetRecordingModel(ctx context.Context, id, model string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE recordings SET model = ? WHERE id = ?`, model, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// LeadTake makes a take of that recording the song's current one as the queue's own pick, and remembers it as
// such: until the user chooses a take (UseTake), MoveLead may still replace it. ErrNotFound when the take is not
// one of the recording's.
func (s *Store) LeadTake(ctx context.Context, recordingID, takeID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var songID string
		err := tx.QueryRowContext(ctx, `SELECT song_id FROM takes WHERE id = ? AND recording_id = ?`, takeID, recordingID).Scan(&songID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return s.lead(ctx, tx, songID, recordingID, takeID)
	})
}

// MoveLead is LeadTake only while the song's current take is still the one the queue picked from that recording:
// false, and nothing changed, when the queue picked none of it, the user has chosen since, or that take already
// leads. Checked and written in one transaction, so a choice the user makes meanwhile is never overwritten.
func (s *Store) MoveLead(ctx context.Context, recordingID, takeID string) (bool, error) {
	moved := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var songID string
		err := tx.QueryRowContext(ctx,
			`SELECT t.song_id FROM takes t
			 JOIN recordings r ON r.id = t.recording_id
			 JOIN songs s ON s.id = t.song_id
			 WHERE t.id = ? AND r.id = ? AND r.led <> '' AND r.led <> t.id AND s.take_id = r.led`,
			takeID, recordingID).Scan(&songID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		moved = true
		return s.lead(ctx, tx, songID, recordingID, takeID)
	})
	return moved && err == nil, err
}

// lead makes the take the song's current one and the one its recording led the song with; no other recording of
// the song leads it any more.
func (s *Store) lead(ctx context.Context, tx *sql.Tx, songID, recordingID, takeID string) error {
	res, err := tx.ExecContext(ctx, `UPDATE songs SET take_id = ?, updated_at = ? WHERE id = ?`,
		takeID, s.stamp().UnixMilli(), songID)
	if err != nil {
		return err
	}
	if err := affected(res); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE recordings SET led = CASE WHEN id = ?1 THEN ?2 ELSE '' END WHERE song_id = ?3 AND (id = ?1 OR led <> '')`,
		recordingID, takeID, songID)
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
// Align, Lines, Fidelity, Extra and Reason are left alone too: the caller holds a take read earlier, and writing
// them back would wipe a listening or a ranking that finished in between.
func (s *Store) UpdateTake(ctx context.Context, t Take) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE takes SET worker_ref = ?, status = ?, stage = ?, fraction = ?, plan = ?, seconds = ?, audio = ?,
		 error = ? WHERE id = ?`,
		t.WorkerRef, t.Status, t.Stage, t.Fraction, t.Plan, t.Seconds, t.Audio, t.Error, t.ID)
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

// QueueAlign asks for the take's lines to be listened for. A take already queued, running or done stays as it is;
// ErrNotFound for an unknown take.
func (s *Store) QueueAlign(ctx context.Context, takeID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE takes SET align = ? WHERE id = ? AND align IN (?, ?)`,
			AlignQueued, takeID, AlignNone, AlignFailed)
		if err != nil {
			return err
		}
		// A row left alone and a row that is not there both change nothing.
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM takes WHERE id = ?`, takeID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ClaimAlign takes the oldest take that waits to be listened to and has its audio, and marks it running; false
// when none waits.
func (s *Store) ClaimAlign(ctx context.Context) (Take, bool, error) {
	var t Take
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM takes WHERE align = ? AND audio <> '' ORDER BY created_at, rowid LIMIT 1`, AlignQueued).Scan(&id)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE takes SET align = ? WHERE id = ?`, AlignRunning, id); err != nil {
			return err
		}
		t, err = one(ctx, tx, scanTake, `SELECT `+takeColumns+` FROM takes WHERE id = ?`, id)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Take{}, false, nil
	}
	if err != nil {
		return Take{}, false, err
	}
	return t, true, nil
}

// RequeueAligns puts the takes marked running back in the queue: after a restart nobody listens to them any more.
func (s *Store) RequeueAligns(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE takes SET align = ? WHERE align = ?`, AlignQueued, AlignRunning)
	return err
}

// SetLines stores what the listening found for a take and marks it done.
func (s *Store) SetLines(ctx context.Context, takeID string, lines []Line, fidelity, extra float64) error {
	if lines == nil {
		lines = []Line{}
	}
	text, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE takes SET align = ?, lines = ?, fidelity = ?, extra = ? WHERE id = ?`,
		AlignDone, string(text), fidelity, extra, takeID)
	if err != nil {
		return err
	}
	return affected(res)
}

// FailAlign marks the listening for a take as failed; QueueAlign may ask again.
func (s *Store) FailAlign(ctx context.Context, takeID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE takes SET align = ? WHERE id = ?`, AlignFailed, takeID)
	if err != nil {
		return err
	}
	return affected(res)
}

// SetReasons stores why each take is shown where it is, by take id, all or none. A take that is gone is skipped:
// its song may have been deleted while the reasons were written.
func (s *Store) SetReasons(ctx context.Context, reasons map[string]string) error {
	if len(reasons) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for id, reason := range reasons {
			if _, err := tx.ExecContext(ctx, `UPDATE takes SET reason = ? WHERE id = ?`, reason, id); err != nil {
				return err
			}
		}
		return nil
	})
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
	if th.Tunes, err = s.Tunes(ctx, songID); err != nil {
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
