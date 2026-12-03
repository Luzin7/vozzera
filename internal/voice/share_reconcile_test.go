package voice

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
)

func TestShareWebhookReconcilesActualLiveKitState(t *testing.T) {
	ctx := context.Background()
	state := newTestState()
	handler, publisher := newWebhookFixture(state)
	roomID, userID := uuid.New(), uuid.New()
	participant := participantOf(userID, "sid-a")
	participant.Streaming = true
	lister := &fakeRoomLister{participants: map[string][]Participant{roomID.String(): {participant}}}
	handler.lister = lister
	event := &livekit.WebhookEvent{Event: webhook.EventTrackPublished, Room: &livekit.Room{Name: roomID.String()}, Track: &livekit.TrackInfo{Source: livekit.TrackSource_SCREEN_SHARE}}
	if err := handler.dispatch(ctx, roomID, event); err != nil {
		t.Fatal(err)
	}
	if got := mustSnapshot(t, state, roomID).Participants; len(got) != 1 || !got[0].Streaming {
		t.Fatalf("presença sem transmissão: %+v", got)
	}
	if got := string(publisher.last().Data); !containsStreaming(got) {
		t.Fatalf("evento sem transmissão: %s", got)
	}
	participant.Streaming = false
	lister.participants[roomID.String()] = []Participant{participant}
	if err := handler.dispatch(ctx, roomID, event); err != nil {
		t.Fatal(err)
	}
	if mustSnapshot(t, state, roomID).Participants[0].Streaming {
		t.Fatal("evento atrasado manteve transmissão encerrada")
	}
}

func containsStreaming(data string) bool {
	return strings.Contains(data, `"streaming":true`)
}

func TestParticipantFromLiveKitTracks(t *testing.T) {
	participant := participantFromEvent(&livekit.ParticipantInfo{Tracks: []*livekit.TrackInfo{{Source: livekit.TrackSource_SCREEN_SHARE_AUDIO}}})
	if participant.Streaming {
		t.Fatal("áudio sozinho não é uma transmissão de vídeo")
	}
	participant = participantFromEvent(&livekit.ParticipantInfo{Tracks: []*livekit.TrackInfo{{Source: livekit.TrackSource_SCREEN_SHARE}}})
	if !participant.Streaming {
		t.Fatal("transmissão de tela não identificada")
	}
}
