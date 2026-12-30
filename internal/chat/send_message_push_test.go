package chat

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type fakePushNotifier struct {
	events []MessagePushEvent
}

func (f *fakePushNotifier) NotifyMessage(event MessagePushEvent) {
	f.events = append(f.events, event)
}

func TestSendMessageService_NotifiesPushAfterPublish(t *testing.T) {
	repo := newFakeRepo()
	roomID := uuid.New()
	senderID := uuid.New()
	repo.createMessage = func(_ context.Context, arg CreateMessageParams) (CreateMessageRow, error) {
		return CreateMessageRow{
			ID:        uuid.New(),
			RoomID:    arg.RoomID,
			UserID:    arg.UserID,
			Content:   arg.Content,
			CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
		}, nil
	}
	pub := &fakePublisher{}
	notifier := &fakePushNotifier{}
	svc := NewSendMessageService(repo, pub, WithPushNotifier(notifier))

	_, err := svc.Execute(context.Background(), SendMessageInput{
		RoomID:   roomID,
		UserID:   senderID,
		Username: "ana",
		Content:  "  olá pessoal  ",
	})
	if err != nil {
		t.Fatalf("Execute() erro: %v", err)
	}
	if len(pub.envelopes) != 1 {
		t.Fatalf("envelopes = %d, want 1", len(pub.envelopes))
	}
	if len(notifier.events) != 1 {
		t.Fatalf("push events = %d, want 1", len(notifier.events))
	}
	ev := notifier.events[0]
	if ev.RoomID != roomID || ev.SenderID != senderID || ev.Username != "ana" || ev.Content != "olá pessoal" {
		t.Errorf("push event = %+v", ev)
	}
}
