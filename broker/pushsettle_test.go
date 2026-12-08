package main

import (
	"context"
	"testing"
	"time"
)

// noReq fails when a push reaches APNs within d.
func noReq(t *testing.T, srv *apnsServer, d time.Duration) {
	t.Helper()
	select {
	case <-srv.got:
		t.Fatalf("pushed: %+v", srv.requests())
	case <-time.After(d):
	}
}

// An item settled within the settle time without the person (here a finished
// turn that the next prompt continues at once) sends no push; one still open
// then does.
func TestPushOnlyWhatIsStillOpen(t *testing.T) {
	h, srv, _, _ := pushHarnessSettle(t, 300*time.Millisecond)
	register(t, h, map[string]any{"token": tokA, "environment": "production", "device": "iPhone"})
	ctx := context.Background()
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s1", "last_assistant_message": "Step done."}, hdr)
	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1"}, hdr)
	noReq(t, srv, 700*time.Millisecond)

	h.post(ctx, h.hook.URL, "/hook", "hook", map[string]any{"hook_event_name": "Stop", "session_id": "s2", "last_assistant_message": "All done."}, hdr)
	noReq(t, srv, 150*time.Millisecond) // not before the settle time
	waitReq(t, srv)
}

// A phei question its team leader holds is the leader's to answer: it shows in
// the inbox without a push, and pushes once phei hands it on to the person.
func TestPheiQuestionHeldByLeaderPushesWhenHandedOn(t *testing.T) {
	h, srv, _, _ := pushHarness(t)
	register(t, h, map[string]any{"token": tokA, "environment": "production", "device": "iPhone"})
	f := newFakePhei(t)
	h.b.phei = newPheiSource(f.srv.URL, "phei-tok")
	ctx := context.Background()

	f.set(pheiQ("q_1", "text", "Which port?", map[string]any{"heldBy": "claude-1"}))
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	if it := h.waitItems(t, 1)[0]; it.HeldBy != "claude-1" {
		t.Fatalf("held question: %+v", it)
	}
	noReq(t, srv, 300*time.Millisecond)

	f.set(pheiQ("q_1", "text", "Which port?", nil)) // the leader hands it on
	if err := h.b.syncPhei(ctx); err != nil {
		t.Fatal(err)
	}
	waitReq(t, srv)
	if it := h.waitItems(t, 1)[0]; it.HeldBy != "" {
		t.Fatalf("handed-on question: %+v", it)
	}
}
