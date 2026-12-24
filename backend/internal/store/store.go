// Package store keeps jamsession's data in SQLite, in the clear.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver" // registers "sqlite3"
	"github.com/trick77/ship/kit/migrate"
	"github.com/trick77/ship/kit/sqlitex"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store is the database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens (creating) dataDir/app.db and applies pending migrations.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", sqlitex.DSN(filepath.Join(dataDir, "app.db"), "_txlock=immediate"))
	if err != nil {
		return nil, err
	}
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := migrate.Up(ctx, db, sub, migrate.Options{Dialect: migrate.SQLite}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db, now: time.Now}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping is the readiness check.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// newID is 32 random hex characters.
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on a supported platform
	}
	return hex.EncodeToString(b)
}

// AddSong stores a new song.
func (s *Store) AddSong(ctx context.Context, title string) (Song, error) {
	song := Song{ID: newID(), Title: title, CreatedAt: s.now().Truncate(time.Millisecond).UTC()}
	_, err := s.db.ExecContext(ctx, `INSERT INTO songs (id, title, created_at) VALUES (?, ?, ?)`,
		song.ID, song.Title, song.CreatedAt.UnixMilli())
	if err != nil {
		return Song{}, err
	}
	return song, nil
}

// Songs lists every song, newest first.
func (s *Store) Songs(ctx context.Context) ([]Song, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, created_at FROM songs ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	songs := []Song{}
	for rows.Next() {
		var song Song
		var ms int64
		if err := rows.Scan(&song.ID, &song.Title, &ms); err != nil {
			return nil, err
		}
		song.CreatedAt = time.UnixMilli(ms).UTC()
		songs = append(songs, song)
	}
	return songs, rows.Err()
}
