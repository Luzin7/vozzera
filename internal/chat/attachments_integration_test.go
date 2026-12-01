package chat

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type attachmentFixture struct {
	ctx    context.Context
	pool   *pgxpool.Pool
	roomID uuid.UUID
	owner  uuid.UUID
	id     uuid.UUID
}

func newAttachmentFixture(t *testing.T) attachmentFixture {
	t.Helper()
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	roomID, _, owner, err := seedReactionMessage(ctx, pool, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO attachments (id,owner_id,object_key,content_type,size_bytes) VALUES ($1,$2,$3,'image/png',42)`, id, owner, id.String())
	if err != nil {
		t.Fatal(err)
	}
	return attachmentFixture{ctx: ctx, pool: pool, roomID: roomID, owner: owner, id: id}
}

func TestAttachmentClaimRollsBackDuplicate(t *testing.T) {
	fixture := newAttachmentFixture(t)
	ctx, pool := fixture.ctx, fixture.pool
	roomID, owner, id := fixture.roomID, fixture.owner, fixture.id
	var err error
	svc := NewSendMessageService(New(pool), &fakePublisher{})
	svc.ConfigureAttachments(NewPgTransactor(pool), testSigner{}, time.Hour)
	in := SendMessageInput{RoomID: roomID, UserID: owner, Username: "alice", AttachmentIDs: []uuid.UUID{id}}
	if _, err = svc.Execute(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Execute(ctx, in); err == nil {
		t.Fatal("duplicate claim succeeded")
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE room_id=$1`, roomID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("messages=%d; want seed plus one", count)
	}
}

func TestConcurrentAttachmentClaimsCreateOneMessage(t *testing.T) {
	fixture := newAttachmentFixture(t)
	ctx, pool := fixture.ctx, fixture.pool
	roomID, owner, id := fixture.roomID, fixture.owner, fixture.id
	var err error
	in := SendMessageInput{RoomID: roomID, UserID: owner, Username: "alice", AttachmentIDs: []uuid.UUID{id}}
	results := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			svc := NewSendMessageService(New(pool), &fakePublisher{})
			svc.ConfigureAttachments(NewPgTransactor(pool), testSigner{}, time.Hour)
			<-start
			_, results[i] = svc.Execute(ctx, in)
		}(i)
	}
	close(start)
	wg.Wait()
	success := 0
	for _, err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("success=%d", success)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE room_id=$1`, roomID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("messages=%d; want seed plus one", count)
	}
}

func TestCannotClaimAnotherUsersAttachment(t *testing.T) {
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
	_, _, other, err := seedReactionMessage(ctx, pool, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO attachments (id,owner_id,object_key,content_type,size_bytes) VALUES ($1,$2,$3,'image/png',42)`, id, owner, id.String())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewSendMessageService(New(pool), &fakePublisher{})
	svc.ConfigureAttachments(NewPgTransactor(pool), testSigner{}, time.Hour)
	_, err = svc.Execute(ctx, SendMessageInput{RoomID: roomID, UserID: other, Username: "other", AttachmentIDs: []uuid.UUID{id}})
	if err == nil {
		t.Fatal("claimed attachment owned by another user")
	}
	var claimed bool
	if err = pool.QueryRow(ctx, `SELECT message_id IS NOT NULL FROM attachments WHERE id=$1`, id).Scan(&claimed); err != nil {
		t.Fatal(err)
	}
	if claimed {
		t.Fatal("attachment was claimed")
	}
}
