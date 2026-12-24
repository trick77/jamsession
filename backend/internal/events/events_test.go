package events

import (
	"testing"

	"github.com/trick77/ship/kit/waittest"

	"github.com/trick77/jamsession/backend/internal/api"
)

var _ api.Notifier = (*Hub)(nil)

func TestChanged_ReachesTheSongOnly(t *testing.T) {
	h := New()
	a, cancelA, ok := h.Subscribe("a")
	if !ok {
		t.Fatal("subscribe a refused")
	}
	defer cancelA()
	b, cancelB, ok := h.Subscribe("b")
	if !ok {
		t.Fatal("subscribe b refused")
	}
	defer cancelB()

	h.Changed("a")
	waittest.Recv(t, "a's notification", a)
	// Publishing is synchronous: had b been notified, it would be buffered by now.
	select {
	case <-b:
		t.Fatal("b was notified of a's change")
	default:
	}
	h.Changed("b")
	waittest.Recv(t, "b's notification", b)
}

func TestChanged_CoalescesAndNeverBlocks(t *testing.T) {
	h := New()
	ch, cancel, _ := h.Subscribe("a")
	defer cancel()
	// Nobody reads: none of these may block, and together they are one notification.
	for range 100 {
		h.Changed("a")
	}
	h.Changed("nobody listens")
	waittest.Recv(t, "the notification", ch)
	select {
	case <-ch:
		t.Fatal("a second notification was queued")
	default:
	}
	// The next change is delivered again.
	h.Changed("a")
	waittest.Recv(t, "the next notification", ch)
}

func TestSubscribe_EveryListenerOfASong(t *testing.T) {
	h := New()
	one, cancelOne, _ := h.Subscribe("a")
	two, cancelTwo, _ := h.Subscribe("a")
	h.Changed("a")
	waittest.Recv(t, "first listener", one)
	waittest.Recv(t, "second listener", two)

	cancelOne()
	cancelOne() // twice is fine
	waittest.Done(t, "first channel closed", one)
	if h.Len() != 1 {
		t.Fatalf("songs listened to: %d, want 1 while one listener is left", h.Len())
	}
	h.Changed("a")
	waittest.Recv(t, "second listener after the first left", two)
	cancelTwo()
	if h.Len() != 0 {
		t.Fatalf("songs listened to: %d, want 0 after the last listener left", h.Len())
	}
	h.Changed("a") // nobody left: must not panic or block
}

func TestClose(t *testing.T) {
	h := New()
	ch, cancel, _ := h.Subscribe("a")
	h.Close()
	h.Close()
	waittest.Done(t, "channel closed by Close", ch)
	cancel() // after Close is fine
	if _, _, ok := h.Subscribe("a"); ok {
		t.Fatal("subscribe after Close accepted")
	}
	h.Changed("a")
	if h.Len() != 0 {
		t.Fatalf("songs listened to: %d, want 0", h.Len())
	}
}
