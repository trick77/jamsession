package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
)

const songColumns = `s.id, COALESCE(s.artist_id, ''), COALESCE(a.name, ''), COALESCE(s.album_id, ''),
	COALESCE(al.title, ''), s.track, s.title, s.lyrics_id, s.style_id, s.take_id, s.cover_id, s.tune_id,
	COALESCE(c.hue, a.hue, -1), s.created_at, s.updated_at`

// The cover is joined only when it can give the page its colour: finished and looked at. Any other leaves the
// colour to the artist.
const songFrom = ` FROM songs s
	LEFT JOIN artists a ON a.id = s.artist_id
	LEFT JOIN albums al ON al.id = s.album_id
	LEFT JOIN covers c ON c.id = s.cover_id AND c.status = 'done' AND c.hue >= 0`

func scanSong(rows *sql.Rows) (Song, error) {
	var song Song
	var created, updated int64
	err := rows.Scan(&song.ID, &song.ArtistID, &song.Artist, &song.AlbumID, &song.Album, &song.Track, &song.Title,
		&song.LyricsID, &song.StyleID, &song.TakeID, &song.CoverID, &song.TuneID, &song.Hue, &created, &updated)
	song.CreatedAt, song.UpdatedAt = fromMillis(created), fromMillis(updated)
	return song, err
}

func scanNamed(rows *sql.Rows) (named, error) {
	var n named
	err := rows.Scan(&n.id, &n.name)
	return n, err
}

// sameName is the first of the rows whose name is that one, whatever its capitals. Compared here and not in
// SQLite, whose NOCASE knows no "Ä".
func sameName(rows []named, name string) (named, bool) {
	i := slices.IndexFunc(rows, func(n named) bool { return strings.EqualFold(n.name, name) })
	if i < 0 {
		return named{}, false
	}
	return rows[i], true
}

// respelled reports whether a stored name gives way to the same one spelled otherwise: only one typed without any
// capitals does, so that a name once written properly is never undone by a hasty one.
func respelled(stored, name string) bool {
	return stored != name && stored == strings.ToLower(stored)
}

// artistID finds the artist of that name, creating it; "" for an empty name. One kept all in lowercase takes the
// capitals of the name.
func (s *Store) artistID(ctx context.Context, q querier, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	artists, err := collect(ctx, q, scanNamed, `SELECT id, name FROM artists ORDER BY created_at, rowid`)
	if err != nil {
		return "", err
	}
	if a, ok := sameName(artists, name); ok {
		if respelled(a.name, name) {
			_, err = q.ExecContext(ctx, `UPDATE artists SET name = ? WHERE id = ?`, name, a.id)
		}
		return a.id, err
	}
	id := newID()
	_, err = q.ExecContext(ctx, `INSERT INTO artists (id, name, created_at) VALUES (?, ?, ?)`, id, name, s.stamp().UnixMilli())
	return id, err
}

// nullable is NULL for an empty id.
func nullable(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// CreateSong starts a song by the named artist ("" for none yet).
func (s *Store) CreateSong(ctx context.Context, artist string) (Song, error) {
	id := newID()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		artistID, err := s.artistID(ctx, tx, artist)
		if err != nil {
			return err
		}
		now := s.stamp().UnixMilli()
		_, err = tx.ExecContext(ctx, `INSERT INTO songs (id, artist_id, created_at, updated_at) VALUES (?, ?, ?, ?)`,
			id, nullable(artistID), now, now)
		return err
	})
	if err != nil {
		return Song{}, err
	}
	return s.Song(ctx, id)
}

// Song is the song of that id.
func (s *Store) Song(ctx context.Context, id string) (Song, error) {
	return one(ctx, s.db, scanSong, `SELECT `+songColumns+songFrom+` WHERE s.id = ?`, id)
}

// Songs lists every song, the last changed first.
func (s *Store) Songs(ctx context.Context) ([]Song, error) {
	return collect(ctx, s.db, scanSong, `SELECT `+songColumns+songFrom+` ORDER BY s.updated_at DESC, s.id`)
}

// DeleteSong removes a song with its thread, versions, takes, covers and tunes. The references it looked up stay:
// they belong to every song. The caller removes the files (AudioFiles, CoverFiles, TuneFiles).
func (s *Store) DeleteSong(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM songs WHERE id = ?`, id)
		if err != nil {
			return err
		}
		return affected(res)
	})
}

// SetTitle names the song.
func (s *Store) SetTitle(ctx context.Context, songID, title string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE songs SET title = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(title), s.stamp().UnixMilli(), songID)
	if err != nil {
		return err
	}
	return affected(res)
}

// SetArtist puts the song under the named artist, creating it; "" takes the artist away. A song that changes
// artist leaves its album, which stays with the artist it was made under.
func (s *Store) SetArtist(ctx context.Context, songID, artist string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		artistID, err := s.artistID(ctx, tx, artist)
		if err != nil {
			return err
		}
		// Every right-hand side reads the row as it was, so the two CASEs compare against the artist before the move.
		res, err := tx.ExecContext(ctx,
			`UPDATE songs SET artist_id = ?1,
			 album_id = CASE WHEN artist_id IS ?1 THEN album_id END,
			 track = CASE WHEN artist_id IS ?1 THEN track ELSE 0 END,
			 updated_at = ?2 WHERE id = ?3`,
			nullable(artistID), s.stamp().UnixMilli(), songID)
		if err != nil {
			return err
		}
		return affected(res)
	})
}

func scanLyrics(rows *sql.Rows) (Lyrics, error) {
	var l Lyrics
	var created int64
	err := rows.Scan(&l.ID, &l.SongID, &l.BaseID, &l.Body, &l.Language, &created)
	l.CreatedAt = fromMillis(created)
	return l, err
}

const lyricsColumns = `id, song_id, base_id, body, language, created_at`

// AddLyrics stores a new version of the song's words. It does not become the current one: UseLyrics does that.
func (s *Store) AddLyrics(ctx context.Context, songID, body, language string) (Lyrics, error) {
	return s.AddLyricsFrom(ctx, songID, "", body, language)
}

// AddLyricsFrom is AddLyrics for a version rewritten from baseID, so its card can show what changed against the
// version it came from, which is not always the one made just before.
func (s *Store) AddLyricsFrom(ctx context.Context, songID, baseID, body, language string) (Lyrics, error) {
	l := Lyrics{ID: newID(), SongID: songID, BaseID: baseID, Body: body, Language: language, CreatedAt: s.stamp()}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.touch(ctx, tx, songID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO lyrics (`+lyricsColumns+`) VALUES (?, ?, ?, ?, ?, ?)`,
			l.ID, l.SongID, l.BaseID, l.Body, l.Language, l.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return Lyrics{}, err
	}
	return l, nil
}

// Lyrics is the lyrics version of that id.
func (s *Store) Lyrics(ctx context.Context, id string) (Lyrics, error) {
	return one(ctx, s.db, scanLyrics, `SELECT `+lyricsColumns+` FROM lyrics WHERE id = ?`, id)
}

func scanStyle(rows *sql.Rows) (Style, error) {
	var st Style
	var created int64
	err := rows.Scan(&st.ID, &st.SongID, &st.Summary, &st.Caption, &st.BPM, &st.Keyscale, &st.Beats, &st.Seconds,
		&st.SheetID, &st.Genre, &created)
	st.CreatedAt = fromMillis(created)
	return st, err
}

const styleColumns = `id, song_id, summary, caption, bpm, keyscale, beats, seconds, sheet_id, genre, created_at`

// AddStyle stores a new version of how the song sounds; ID and CreatedAt are set here. It does not become the
// current one: UseStyle does that.
func (s *Store) AddStyle(ctx context.Context, st Style) (Style, error) {
	st.ID, st.CreatedAt = newID(), s.stamp()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.touch(ctx, tx, st.SongID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO styles (`+styleColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			st.ID, st.SongID, st.Summary, st.Caption, st.BPM, st.Keyscale, st.Beats, st.Seconds, st.SheetID,
			st.Genre, st.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return Style{}, err
	}
	return st, nil
}

// Style is the style version of that id.
func (s *Store) Style(ctx context.Context, id string) (Style, error) {
	return one(ctx, s.db, scanStyle, `SELECT `+styleColumns+` FROM styles WHERE id = ?`, id)
}

// Statements that make a version the song's current one, only when it is the song's.
const (
	useLyrics = `UPDATE songs SET lyrics_id = ?, updated_at = ? WHERE id = ? AND EXISTS (SELECT 1 FROM lyrics WHERE id = ? AND song_id = ?)`
	useStyle  = `UPDATE songs SET style_id = ?, updated_at = ? WHERE id = ? AND EXISTS (SELECT 1 FROM styles WHERE id = ? AND song_id = ?)`
	useTake   = `UPDATE songs SET take_id = ?, updated_at = ? WHERE id = ? AND EXISTS (SELECT 1 FROM takes WHERE id = ? AND song_id = ?)`
	useCover  = `UPDATE songs SET cover_id = ?, updated_at = ? WHERE id = ? AND EXISTS (SELECT 1 FROM covers WHERE id = ? AND song_id = ?)`
	useTune   = `UPDATE songs SET tune_id = ?, updated_at = ? WHERE id = ? AND EXISTS (SELECT 1 FROM tunes WHERE id = ? AND song_id = ? AND status = 'ready')`
)

// use runs one of the statements above; ErrNotFound when the row is not the song's.
func (s *Store) use(ctx context.Context, query, songID, id string) error {
	res, err := s.db.ExecContext(ctx, query, id, s.stamp().UnixMilli(), songID, id, songID)
	if err != nil {
		return err
	}
	return affected(res)
}

// UseLyrics makes a lyrics version the song's current one.
func (s *Store) UseLyrics(ctx context.Context, songID, lyricsID string) error {
	return s.use(ctx, useLyrics, songID, lyricsID)
}

// UseStyle makes a style version the song's current one.
func (s *Store) UseStyle(ctx context.Context, songID, styleID string) error {
	return s.use(ctx, useStyle, songID, styleID)
}

// UseTake makes a take the song's current one because the user chose it: from then on no recording leads the song
// (LeadTake), so the ranking leaves the choice alone, also when the take chosen is the one the queue had picked.
func (s *Store) UseTake(ctx context.Context, songID, takeID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, useTake, takeID, s.stamp().UnixMilli(), songID, takeID, songID)
		if err != nil {
			return err
		}
		if err := affected(res); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE recordings SET led = '' WHERE song_id = ? AND led <> ''`, songID)
		return err
	})
}

// UseCover makes a cover the song's current one.
func (s *Store) UseCover(ctx context.Context, songID, coverID string) error {
	return s.use(ctx, useCover, songID, coverID)
}

func scanExclusion(rows *sql.Rows) (Exclusion, error) {
	var e Exclusion
	var created int64
	err := rows.Scan(&e.ID, &e.SongID, &e.Text, &created)
	e.CreatedAt = fromMillis(created)
	return e, err
}

// AddExclusion records something the song must never have; songID "" holds for every song.
func (s *Store) AddExclusion(ctx context.Context, songID, text string) (Exclusion, error) {
	e := Exclusion{ID: newID(), SongID: songID, Text: strings.TrimSpace(text), CreatedAt: s.stamp()}
	_, err := s.db.ExecContext(ctx, `INSERT INTO exclusions (id, song_id, text, created_at) VALUES (?, ?, ?, ?)`,
		e.ID, nullable(e.SongID), e.Text, e.CreatedAt.UnixMilli())
	if err != nil {
		return Exclusion{}, err
	}
	return e, nil
}

// RemoveExclusion drops an exclusion.
func (s *Store) RemoveExclusion(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM exclusions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return affected(res)
}

// Exclusions lists what holds for the song: its own and those of every song, oldest first.
func (s *Store) Exclusions(ctx context.Context, songID string) ([]Exclusion, error) {
	return collect(ctx, s.db, scanExclusion,
		`SELECT id, COALESCE(song_id, ''), text, created_at FROM exclusions WHERE song_id IS NULL OR song_id = ?
		 ORDER BY created_at, rowid`, songID)
}

// AddRun records a language-model call; ID and CreatedAt are set here.
func (s *Store) AddRun(ctx context.Context, r Run) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO runs (id, song_id, role, model, prompt, input_tokens, output_tokens, cost_nano_usd, ms, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID(), nullable(r.SongID), r.Role, r.Model, r.Prompt, r.InputTokens, r.OutputTokens, r.CostNanoUSD, r.Millis,
		s.stamp().UnixMilli())
	return err
}
