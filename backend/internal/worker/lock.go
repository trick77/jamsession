package worker

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// errLocked: another tool on the Mac holds the render lock.
var errLocked = errors.New("render lock held by another process")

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
		return errors.New("worker is shutting down")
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

// lockBusy says whether the render lock is held, by this worker or by another tool.
func (s *Server) lockBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock != nil {
		return true
	}
	f, err := os.Open(s.cfg.LockPath)
	if err != nil {
		return false // no lock file yet: nobody has ever taken it
	}
	defer func() { _ = f.Close() }() // closing also drops the lock the probe took
	// flock cannot be asked who holds it, only tried. The probe holds the lock for the instant between this line
	// and the close; mu keeps our own record requests out of that instant.
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil // #nosec G115 -- a file descriptor
}
