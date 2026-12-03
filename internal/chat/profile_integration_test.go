package chat

import (
	"context"
	"encoding/json"
	"testing"
)

func TestMessageHistoryIncludesProfile(t *testing.T) {
	ctx := context.Background()
	pool := newIntegrationPool(t)
	roomID, _ := seedProfiledMessage(t, pool)
	rows, err := New(pool).GetMessagesByRoom(ctx, GetMessagesByRoomParams{RoomID: roomID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	messages := MessagesPresenter(rows, nil)
	if len(messages) != 1 || messages[0].DisplayName != "Carol" || messages[0].AvatarURL == "" {
		t.Fatalf("messages=%+v", messages)
	}
}

func TestMessageEventIncludesProfile(t *testing.T) {
	ctx := context.Background()
	pool := newIntegrationPool(t)
	roomID, owner := seedProfiledMessage(t, pool)
	publisher := &fakePublisher{}
	_, err := NewSendMessageService(New(pool), publisher).Execute(ctx, SendMessageInput{RoomID: roomID, UserID: owner, Username: "user", Content: "oi"})
	if err != nil {
		t.Fatal(err)
	}
	var payload MessagePayload
	if err = json.Unmarshal(publisher.envelopes[0].Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.DisplayName != "Carol" || payload.AvatarURL == "" {
		t.Fatalf("payload=%+v", payload)
	}
}
