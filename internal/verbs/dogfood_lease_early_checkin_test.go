package verbs

import (
	"testing"
	"time"
)

// Regression: a holder granted at 08:42:49 (check-in due 08:52:49) was released
// at 08:45:36 because a waiter's join started the silence countdown.
func TestLease_QueueJoinDoesNotShortenCheckinDeadline(t *testing.T) {
	h := newLeaseHarness(t)
	granted := h.now
	h.claim("A", 0)
	h.take()
	h.advance(101 * time.Second)
	h.claim("B", 0)
	early := h.take() // heads-up that someone is waiting
	if len(early) != 1 || early[0].Kind != "checkin" || early[0].TaskID != "A" {
		t.Fatalf("early notice = %v", kindsOf(early))
	}
	h.advance(5 * time.Second)
	h.claim("C", 0)
	h.wantQueue("B", "C")
	h.wantKinds()

	// Every scheduler tick up to the due time leaves A alone.
	due := granted.Add(600 * time.Second)
	for h.now.Add(5 * time.Second).Before(due) {
		h.advance(5 * time.Second)
	}
	if h.holderID() != "A" {
		t.Fatalf("holder = %q before the check-in was due", h.holderID())
	}
	h.wantKinds()

	h.now = due
	h.tick()
	h.wantKinds("checkin:A") // the due check-in; its reply window starts now
	if !cancelled(h.cans, early[0].DeliveryID) {
		t.Fatalf("early notice not cancelled: %+v", h.cans)
	}
	h.advance(29 * time.Second)
	h.wantKinds()
	h.advance(time.Second)
	h.wantKinds("final:A")
	h.advance(30 * time.Second)
	h.wantKinds("released:A", "grant:B")
	h.wantQueue("C")
}

// A restart must not promote the early heads-up into a due check-in.
func TestLease_RestartKeepsEarlyCheckinUndue(t *testing.T) {
	h := newLeaseHarness(t)
	h.claim("A", 0)
	h.claim("B", 0)
	h.take()
	h.now = h.now.Add(11 * time.Minute) // iris was down across the due time
	RecoverLeaseAfterRestart(h.st, h.now, h.cfg)
	h.tick()
	h.wantKinds("checkin:A")
	h.advance(29 * time.Second)
	h.wantKinds()
}
