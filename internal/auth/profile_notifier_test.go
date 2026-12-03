package auth

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

type profileReaderStub struct{ row GetPublicProfileRow }

func (s profileReaderStub) GetPublicProfile(context.Context, uuid.UUID) (GetPublicProfileRow, error) {
	return s.row, nil
}

type profilePublisherStub struct{ envelope realtime.Envelope }

func (p *profilePublisherStub) Publish(_ context.Context, _ realtime.Topic, event realtime.Envelope) error {
	p.envelope = event
	return nil
}

func TestProfileNotifierPublishesUpdatedValues(t *testing.T) {
	id := uuid.New()
	publisher := &profilePublisherStub{}
	repo := profileReaderStub{row: GetPublicProfileRow{ID: id, Username: "ana", DisplayName: "Ana", Bio: "Olá", AvatarKey: "key", AvatarVersion: 2}}
	if err := NewProfileBroadcaster(repo, publisher).ProfileChanged(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(publisher.envelope.Data, &data); err != nil {
		t.Fatal(err)
	}
	if publisher.envelope.Type != "user.profile.updated" || data["display_name"] != "Ana" || data["avatar_url"] == "" || data["status_text"] != "" || data["bio"] != "Olá" {
		t.Fatalf("event=%+v data=%+v", publisher.envelope, data)
	}
}

func TestProfileNotifierPublishesEmptyBioWhenUnset(t *testing.T) {
	id := uuid.New()
	publisher := &profilePublisherStub{}
	repo := profileReaderStub{row: GetPublicProfileRow{ID: id, Username: "ana"}}
	if err := NewProfileBroadcaster(repo, publisher).ProfileChanged(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(publisher.envelope.Data, &data); err != nil {
		t.Fatal(err)
	}
	if bio, ok := data["bio"]; !ok || bio != "" {
		t.Fatalf("data=%+v", data)
	}
}
