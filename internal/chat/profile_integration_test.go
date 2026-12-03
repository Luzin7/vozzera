package chat

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMessageHistoryIncludesProfile(t *testing.T) {
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	roomID, _, owner, err := seedReactionMessage(ctx, pool, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE users SET display_name='Carol', avatar_key='avatar', avatar_version=3 WHERE id=$1`, owner)
	if err != nil {
		t.Fatal(err)
	}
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
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	roomID, _, owner, err := seedReactionMessage(ctx, pool, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE users SET display_name='Carol', avatar_key='avatar', avatar_version=3 WHERE id=$1`, owner)
	if err != nil {
		t.Fatal(err)
	}
	publisher := &fakePublisher{}
	_, err = NewSendMessageService(New(pool), publisher).Execute(ctx, SendMessageInput{RoomID: roomID, UserID: owner, Username: "user", Content: "oi"})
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
