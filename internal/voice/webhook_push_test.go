package voice

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

type fakeVoicePushNotifier struct {
	events []VoiceJoinPushEvent
}

func (f *fakeVoicePushNotifier) NotifyVoiceJoin(event VoiceJoinPushEvent) {
	f.events = append(f.events, event)
}

func TestWebhook_JoinedNotifiesPushOnceAcrossRetries(t *testing.T) {
	state := newTestState()
	publisher := &lockedPublisher{}
	notifier := &fakeVoicePushNotifier{}
	handler := NewWebhookHandler(
		webhookKey,
		webhookSecret,
		state,
		publisher,
		NewRecentLeaves(),
		&fakeVoiceTracker{},
		WithPushNotifier(notifier),
	)
	roomID, userID := uuid.New(), uuid.New()
	spec := joinedSpec(roomID, userID, "sid-retry", 1_700_000_000)

	first := serveWebhook(handler, signedWebhookRequest(t, spec))
	second := serveWebhook(handler, signedWebhookRequest(t, spec))

	if first != http.StatusOK || second != http.StatusOK {
		t.Fatalf("status = %d e %d, want 200", first, second)
	}
	if len(notifier.events) != 1 {
		t.Fatalf("push events = %d, want 1 (retry must not duplicate)", len(notifier.events))
	}
	ev := notifier.events[0]
	if ev.RoomID != roomID || ev.UserID != userID || ev.Username != "alice" {
		t.Errorf("push event = %+v", ev)
	}
}

func TestJoinResultIsNew_MemoryState(t *testing.T) {
	state := newTestState()
	roomID := uuid.New()
	p := participantOf(uuid.New(), "sid-1")

	first := mustJoin(t, state, roomID, p, at(0))
	second := mustJoin(t, state, roomID, p, at(1))

	if !first.IsNew {
		t.Errorf("first.IsNew = false, want true")
	}
	if second.IsNew {
		t.Errorf("second.IsNew = true, want false")
	}
}
