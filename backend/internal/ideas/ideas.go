// Package ideas keeps the start page's song ideas fresh: it shows the newest set and has the writing model write
// a new one when the app is opened and the newest is old.
package ideas

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

const (
	// MaxAge is how old the newest set may be before opening the app has a new one written (owner: only when the
	// app is opened, and not within 60 minutes of the last).
	MaxAge = time.Hour
	// retryAfter is how long a failed writing is left alone: a wrong key must not cost a call per page view.
	retryAfter = 5 * time.Minute
	// writeTimeout ends a writing that hangs; the next opening of the app starts another.
	writeTimeout = 2 * time.Minute
	// remembered is how many earlier sets the writer is told not to repeat.
	remembered = 12
	// titles is how many songs the writer is told about at most: a long library must not grow the request.
	titles = 40
)

// Store is what the service needs of the database; *store.Store has it.
type Store interface {
	AddIdeas(ctx context.Context, texts []string) (store.Ideas, error)
	RecentIdeas(ctx context.Context, limit int) ([]store.Ideas, error)
	Songs(ctx context.Context) ([]store.Song, error)
}

// Writer writes a set of ideas; *studio.Studio is one.
type Writer interface {
	Ideas(ctx context.Context, req studio.IdeasRequest) ([]string, error)
}

// Service is an api.Ideas.
type Service struct {
	store  Store
	writer Writer
	log    *slog.Logger
	now    func() time.Time
	// base is the context a writing runs under: it outlives the request that started it and ends with the process.
	base context.Context

	mu sync.Mutex
	// writing is open while a set is being written and closed when that ended; nil otherwise.
	writing chan struct{}
	// failed is when the last writing failed; zero after one that worked.
	failed time.Time
	wg     sync.WaitGroup
}

var _ api.Ideas = (*Service)(nil)

// New builds the service. A writing runs under base, not under the request that started it.
func New(base context.Context, st Store, w Writer, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: st, writer: w, log: log, now: time.Now, base: base}
}

// Wait returns when no writing runs any more; call it after base ended and before the store closes.
func (s *Service) Wait() { s.wg.Wait() }

// newest is the newest stored set; Seq 0 for none.
func (s *Service) newest(ctx context.Context) (store.Ideas, error) {
	sets, err := s.store.RecentIdeas(ctx, 1)
	if err != nil || len(sets) == 0 {
		return store.Ideas{Texts: []string{}}, err
	}
	return sets[0], nil
}

// Current implements api.Ideas.
func (s *Service) Current(ctx context.Context) (api.IdeaSet, error) {
	// Read under the lock: a writing that ends takes it to say so, and has stored its set by then. Read before,
	// a set that was just replaced would still look old and start a second writing.
	s.mu.Lock()
	defer s.mu.Unlock()
	set, err := s.newest(ctx)
	if err != nil {
		return api.IdeaSet{}, err
	}
	now := s.now()
	old := set.Seq == 0 || now.Sub(set.CreatedAt) >= MaxAge
	rested := s.failed.IsZero() || now.Sub(s.failed) >= retryAfter
	if s.writing == nil && old && rested && s.base.Err() == nil {
		done := make(chan struct{})
		s.writing = done
		s.wg.Go(func() { s.write(done) })
	}
	return api.IdeaSet{Seq: set.Seq, Ideas: set.Texts, Refreshing: s.writing != nil}, nil
}

// After implements api.Ideas.
func (s *Service) After(ctx context.Context, seq int64) (api.IdeaSet, error) {
	for {
		// Read before the set: a writing that ends in between has stored its set by the time the set is read.
		s.mu.Lock()
		writing := s.writing
		s.mu.Unlock()
		set, err := s.newest(ctx)
		if err != nil {
			return api.IdeaSet{}, err
		}
		if set.Seq > seq || writing == nil {
			return api.IdeaSet{Seq: set.Seq, Ideas: set.Texts, Refreshing: writing != nil && set.Seq <= seq}, nil
		}
		select {
		case <-writing:
		case <-ctx.Done():
			return api.IdeaSet{}, ctx.Err()
		}
	}
}

// write has one set written and stored, then closes done.
func (s *Service) write(done chan struct{}) {
	ctx, cancel := context.WithTimeout(s.base, writeTimeout)
	defer cancel()
	err := s.writeSet(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "ideas: no new set", logging.Err(err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = time.Time{}
	if err != nil {
		s.failed = s.now()
	}
	s.writing = nil
	close(done)
}

func (s *Service) writeSet(ctx context.Context) error {
	sets, err := s.store.RecentIdeas(ctx, remembered)
	if err != nil {
		return err
	}
	req := studio.IdeasRequest{Day: s.now()}
	for _, set := range sets {
		req.Recent = append(req.Recent, set.Texts...)
	}
	songs, err := s.store.Songs(ctx)
	if err != nil {
		return err
	}
	for _, song := range songs {
		if song.Title != "" && len(req.Titles) < titles {
			req.Titles = append(req.Titles, song.Title)
		}
	}
	texts, err := s.writer.Ideas(ctx, req)
	if err != nil {
		return err
	}
	// Written and paid for: stored even when the process is about to end.
	_, err = s.store.AddIdeas(context.WithoutCancel(ctx), texts)
	return err
}
