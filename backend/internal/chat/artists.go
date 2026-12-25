package chat

import (
	"context"
	"strings"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// ArtistStore is what the artists' conversation needs of the database. *store.Store is one.
type ArtistStore interface {
	ArtistPage(ctx context.Context, id string) (store.ArtistPage, error)
	UpdateArtist(ctx context.Context, a store.Artist) error
}

// ArtistWriter rewrites an artist's profile. *studio.Studio is one.
type ArtistWriter interface {
	ArtistProfile(ctx context.Context, req studio.ArtistRequest) (store.Artist, error)
}

// Artists is the conversation of an artist: what the user says about them becomes their profile. It implements
// api.Artists.
type Artists struct {
	store  ArtistStore
	writer ArtistWriter
	notify api.Notifier
	// turn lets one change through at a time: each reads the profile, has it rewritten and stores it, and two at
	// once would each undo the other's part.
	turn chan struct{}
}

var _ api.Artists = (*Artists)(nil)

// NewArtists builds the artists' conversation. notify may be nil; with it, the artist's songs are told after a
// change, because their pages show the artist's name and colour.
func NewArtists(st ArtistStore, writer ArtistWriter, notify api.Notifier) *Artists {
	return &Artists{store: st, writer: writer, notify: notify, turn: make(chan struct{}, 1)}
}

// Change rewrites the artist's profile from what the user says and stores it; it answers when that is done.
// ErrEmpty for a text that says nothing, store.ErrNotFound for an artist there is none of, store.ErrTaken when the
// change renames the artist to a name another one has: nothing is stored then.
func (a *Artists) Change(ctx context.Context, artistID, text string) error {
	if text = strings.TrimSpace(text); text == "" {
		return ErrEmpty
	}
	select {
	case a.turn <- struct{}{}:
		defer func() { <-a.turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	page, err := a.store.ArtistPage(ctx, artistID)
	if err != nil {
		return err
	}
	var titles []string
	for _, s := range page.Songs {
		if s.Title != "" {
			titles = append(titles, s.Title)
		}
	}
	next, err := a.writer.ArtistProfile(ctx, studio.ArtistRequest{Artist: page.Artist, Text: text, Songs: titles})
	if err != nil {
		return err
	}
	// Whatever came back, it is this artist that is stored.
	next.ID = page.Artist.ID
	if err := a.store.UpdateArtist(ctx, next); err != nil {
		return err
	}
	if a.notify != nil {
		for _, s := range page.Songs {
			a.notify.Changed(s.ID)
		}
	}
	return nil
}
