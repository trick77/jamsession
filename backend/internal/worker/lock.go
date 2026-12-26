package worker

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// errLocked: another tool on the Mac holds the render lock.
var errLocked = errors.New("render lock held by another process")

// errClosed: the worker is shutting down and takes the render lock for nothing new.
var errClosed = errors.New("worker is shutting down")

// flockFile takes the advisory lock the Mac's GPU tools share, without waiting. The lock lives as long as the
// returned file is open.
func flockFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- a shared directory, other tools read it
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- the configured lock path
	if err != nil {
		// flock needs no write access: a lock file another tool made works read-only too.
		if f, err = os.Open(path); err != nil { // #nosec G304 -- the configured lock path
			return nil, err
		}
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil { // #nosec G115 -- a file descriptor
		_ = f.Close()
		return nil, errLocked
	}
	return f, nil
}

// hold takes the render lock for a record request, or joins the hold of takes already under way: the service queues
// what comes on top, and a second flock from this process would refuse itself.
func (s *Server) hold() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	if s.listening {
		return errLocked // a listening has the GPU; unlike takes it does not queue in the service
	}
	if s.lock == nil {
		f, err := flockFile(s.cfg.LockPath)
		if err != nil {
			return err
		}
		s.lock = f
		s.log.Debug("render lock taken")
	}
	s.holds++
	return nil
}

// listen takes the render lock for a lines or tunes request, without waiting and without joining: a listening wants the
// GPU to itself, so a lock held by anyone, this worker's takes included, refuses it with errLocked. The lock is held
// until release is called, which Close waits for: the aligner ends on the server's context, and the lock must not
// be free while its process still lives; a tunes request still removes its upload.
func (s *Server) listen() (release func(), _ error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errClosed
	}
	if s.lock != nil {
		return nil, errLocked
	}
	f, err := flockFile(s.cfg.LockPath)
	if err != nil {
		return nil, err
	}
	s.lock, s.listening = f, true
	s.wg.Add(1) // under mu and before closed is set, so never beside Close's Wait
	s.log.Debug("render lock taken for a listening")
	return sync.OnceFunc(func() {
		s.mu.Lock()
		s.listening = false
		// A take found under way meanwhile (adopt) keeps the lock; after Close there is none left to keep it.
		s.free()
		s.mu.Unlock()
		s.wg.Done()
	}), nil
}

// settle ends a record request's hold: the lock now stays for its takes (none when the service refused), watched
// until the last one is over.
func (s *Server) settle(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holds--
	for _, id := range ids {
		s.pending[id] = struct{}{}
	}
	if s.closed {
		return // Close frees the lock
	}
	s.watchPending()
	s.free()
}

// adopt takes the render lock for a take that is under way without this worker holding the lock for it: one started
// before the worker restarted, which still uses the GPU. Without waiting: when another tool has taken the lock in the
// meantime, the take stays unguarded and the next look at it tries again.
func (s *Server) adopt(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if _, ok := s.pending[id]; ok {
		return
	}
	if s.lock == nil {
		f, err := flockFile(s.cfg.LockPath)
		if err != nil {
			s.log.Debug("render lock not taken for a take under way", "take", id, "err", err)
			return
		}
		s.lock = f
		s.log.Debug("render lock taken for a take under way", "take", id)
	}
	s.pending[id] = struct{}{}
	s.watchPending()
}

// watchPending starts the watcher unless it runs or has nothing to watch. The caller holds mu.
func (s *Server) watchPending() {
	if len(s.pending) > 0 && !s.watching {
		s.watching = true
		s.wg.Go(s.watch)
	}
}

// free releases the lock once nothing needs it. The caller holds mu.
func (s *Server) free() {
	if s.holds == 0 && len(s.pending) == 0 {
		s.unlock()
	}
}

// unlock gives the lock up. The caller holds mu.
func (s *Server) unlock() {
	if s.lock != nil {
		_ = s.lock.Close()
		s.lock = nil
		s.log.Debug("render lock released")
	}
}

// watch polls the service about the takes the lock is held for and ends when none is left.
func (s *Server) watch() {
	tick := time.NewTicker(s.cfg.Poll)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		s.mu.Lock()
		ids := make([]string, 0, len(s.pending))
		for id := range s.pending {
			ids = append(ids, id)
		}
		s.mu.Unlock()

		var over []string
		gone := false
		for _, id := range ids {
			ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
			sg, err := s.music.session(ctx, id)
			cancel()
			var up *upstreamError
			switch {
			case err == nil:
				if final(mapStatus(sg.Status)) {
					over = append(over, id)
				}
			case errors.As(err, &up) && up.unavailable():
				gone = true // the service is down: nothing of ours uses the GPU any more
			case errors.As(err, &up) && up.status == http.StatusNotFound:
				over = append(over, id) // deleted from the service's library
			}
			// Anything else (a timeout, a broken reply) says nothing about the take: ask again next round.
			if gone {
				break
			}
		}

		s.mu.Lock()
		if gone {
			s.log.Warn("music service gone: render lock released", "takes", len(s.pending))
			s.pending = map[string]struct{}{}
		}
		for _, id := range over {
			delete(s.pending, id)
		}
		if len(s.pending) == 0 {
			s.watching = false
			s.free()
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
}

// lockBusy says whether this worker holds the render lock.
func (s *Server) lockBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock != nil {
		return true
	}
	// Another tool's hold is not looked for: flock can only be tried, never asked, and a try holds the lock for
	// an instant in which that tool's own try would fail and it would skip a render on an idle Mac. A record
	// request finds out by itself and is answered 503.
	return false
}
