// Package events tells the open pages of a song that its thread changed.
package events

import (
	"sync"

	"github.com/trick77/ship/kit/sse"
)

// Hub is an api.Notifier whose notifications reach the subscribers of the song they name. A notification carries
// nothing: the page reads the whole thread again, so any number of them that pile up for a slow reader are worth
// exactly one.
type Hub struct {
	mu     sync.Mutex
	songs  map[string]*song
	closed bool
}

// song is the fan-out of one song. A hub of its own per song keeps a busy song from pushing another song's
// notification out of a reader's buffer.
type song struct {
	hub *sse.Hub[struct{}]
	// n counts the open subscriptions, so the entry goes with its last one.
	n int
}

// New returns a hub with no subscribers.
func New() *Hub {
	return &Hub{songs: map[string]*song{}}
}

// Changed notifies the song's subscribers. It never blocks: a subscriber that has not read its last notification
// yet keeps that one, and nobody listening is fine.
func (h *Hub) Changed(songID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.songs[songID]; s != nil {
		s.hub.PublishLatest(struct{}{})
	}
}

// Subscribe opens a subscription to one song: a channel that receives after every change (once for several that
// arrive before it is read), and cancel, which ends it and closes the channel; cancel is safe to call twice. ok is
// false once the hub is closed.
func (h *Hub) Subscribe(songID string) (ch <-chan struct{}, cancel func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, func() {}, false
	}
	s := h.songs[songID]
	if s == nil {
		s = &song{hub: sse.NewHub[struct{}](sse.HubOptions{Buffer: 1})}
		h.songs[songID] = s
	}
	ch, stop, ok := s.hub.Subscribe("")
	if !ok {
		if s.n == 0 {
			delete(h.songs, songID)
		}
		return nil, func() {}, false
	}
	s.n++
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			stop()
			h.mu.Lock()
			defer h.mu.Unlock()
			s.n--
			// Close starts a fresh map: a song subscribed to after it must not lose its entry to this one.
			if s.n == 0 && h.songs[songID] == s {
				delete(h.songs, songID)
			}
		})
	}, true
}

// Close ends every subscription, closing its channel, so every open stream returns; later Subscribe calls are
// refused. An open stream is never idle, so a server shutdown would otherwise wait out its timeout. Safe to call
// more than once.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, s := range h.songs {
		s.hub.Close()
	}
	h.songs = map[string]*song{}
}

// Len is the number of songs somebody listens to.
func (h *Hub) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.songs)
}
