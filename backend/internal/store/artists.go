package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ErrTaken is returned when an artist is given a name another artist already has.
var ErrTaken = errors.New("store: name taken")

func scanArtist(rows *sql.Rows) (Artist, error) {
	var a Artist
	var created, updated int64
	err := rows.Scan(&a.ID, &a.Name, &a.Sound, &a.Look, &a.Voice, &a.Proven, &a.Hue, &created, &updated)
	a.CreatedAt, a.UpdatedAt = fromMillis(created), fromMillis(updated)
	return a, err
}

const artistColumns = `id, name, sound, look, voice, proven, hue, created_at, updated_at`

// Artist is the artist of that id.
func (s *Store) Artist(ctx context.Context, id string) (Artist, error) {
	return one(ctx, s.db, scanArtist, `SELECT `+artistColumns+` FROM artists WHERE id = ?`, id)
}

// Artists lists every artist by name.
func (s *Store) Artists(ctx context.Context) ([]Artist, error) {
	return collect(ctx, s.db, scanArtist, `SELECT `+artistColumns+` FROM artists ORDER BY name COLLATE NOCASE, id`)
}

// UpdateArtist stores the profile of the artist a.ID: name, the four texts and the hue. ErrTaken when another
// artist goes by that name, compared as artistID finds one: otherwise two artists would answer to one name and a
// song set to it would land with whichever is older.
func (s *Store) UpdateArtist(ctx context.Context, a Artist) error {
	name := strings.TrimSpace(a.Name)
	return s.tx(ctx, func(tx *sql.Tx) error {
		others, err := collect(ctx, tx, scanNamed, `SELECT id, name FROM artists WHERE id <> ?`, a.ID)
		if err != nil {
			return err
		}
		_, taken := sameName(others, name)
		res, err := tx.ExecContext(ctx,
			`UPDATE artists SET name = ?, sound = ?, look = ?, voice = ?, proven = ?, hue = ?, updated_at = ? WHERE id = ?`,
			name, a.Sound, a.Look, a.Voice, a.Proven, a.Hue, s.stamp().UnixMilli(), a.ID)
		if err != nil {
			return err
		}
		// An unknown id is reported before a taken name: there is no artist the name could not be given to.
		if err := affected(res); err != nil {
			return err
		}
		if taken {
			return ErrTaken
		}
		return nil
	})
}

// ArtistPage is the artist with their albums in the order made and their songs, the last changed first.
func (s *Store) ArtistPage(ctx context.Context, id string) (ArtistPage, error) {
	var page ArtistPage
	// One transaction: the songs name albums, and a change between the reads could name one the list lacks.
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if page.Artist, err = one(ctx, tx, scanArtist, `SELECT `+artistColumns+` FROM artists WHERE id = ?`, id); err != nil {
			return err
		}
		if page.Albums, err = albums(ctx, tx, id); err != nil {
			return err
		}
		page.Songs, err = collect(ctx, tx, scanSong,
			`SELECT `+songColumns+songFrom+` WHERE s.artist_id = ? ORDER BY s.updated_at DESC, s.id`, id)
		return err
	})
	if err != nil {
		return ArtistPage{}, err
	}
	return page, nil
}

func scanAlbum(rows *sql.Rows) (Album, error) {
	var al Album
	var created int64
	err := rows.Scan(&al.ID, &al.ArtistID, &al.Title, &created)
	al.CreatedAt = fromMillis(created)
	return al, err
}

// albums lists the albums under that artist ("" for those under none) in the order made.
func albums(ctx context.Context, q querier, artistID string) ([]Album, error) {
	return collect(ctx, q, scanAlbum,
		`SELECT id, COALESCE(artist_id, ''), title, created_at FROM albums WHERE artist_id IS ? ORDER BY created_at, rowid`,
		nullable(artistID))
}

// Albums lists the artist's albums in the order made; "" lists those of songs without an artist.
func (s *Store) Albums(ctx context.Context, artistID string) ([]Album, error) {
	return albums(ctx, s.db, artistID)
}

// SetAlbum puts the song on the album of that title under the song's artist, creating it, as the last track; ""
// takes the song off its album. A song already on that album keeps its place.
func (s *Store) SetAlbum(ctx context.Context, songID, title string) error {
	title = strings.TrimSpace(title)
	return s.tx(ctx, func(tx *sql.Tx) error {
		var artistID, current sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT artist_id, album_id FROM songs WHERE id = ?`, songID).Scan(&artistID, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.stamp().UnixMilli()
		if title == "" {
			_, err := tx.ExecContext(ctx, `UPDATE songs SET album_id = NULL, track = 0, updated_at = ? WHERE id = ?`, now, songID)
			return err
		}
		made, err := collect(ctx, tx, scanNamed,
			`SELECT id, title FROM albums WHERE artist_id IS ? ORDER BY created_at, rowid`, nullable(artistID.String))
		if err != nil {
			return err
		}
		album, ok := sameName(made, title)
		albumID := album.id
		if !ok {
			albumID = newID()
			if _, err := tx.ExecContext(ctx, `INSERT INTO albums (id, artist_id, title, created_at) VALUES (?, ?, ?, ?)`,
				albumID, nullable(artistID.String), title, now); err != nil {
				return err
			}
		} else if respelled(album.name, title) {
			if _, err := tx.ExecContext(ctx, `UPDATE albums SET title = ? WHERE id = ?`, title, albumID); err != nil {
				return err
			}
		}
		if current.String == albumID {
			return nil
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE songs SET album_id = ?1, updated_at = ?2,
			 track = (SELECT COALESCE(MAX(track), 0) + 1 FROM songs WHERE album_id = ?1) WHERE id = ?3`,
			albumID, now, songID)
		return err
	})
}
