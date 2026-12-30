package push

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeRoomReader struct {
	info RoomInfo
	err  error
}

func (f fakeRoomReader) GetRoomInfo(context.Context, uuid.UUID) (RoomInfo, error) {
	return f.info, f.err
}

type fakeVoiceReader struct {
	ids []uuid.UUID
	err error
}

func (f fakeVoiceReader) ActiveUserIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return f.ids, f.err
}

func TestDispatcher_DropsWhenQueueFullWithoutBlocking(t *testing.T) {
	gate := make(chan struct{})
	repo := &fakePushRepo{
		listTargetsFn: func(context.Context, ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error) {
			<-gate
			return nil, nil
		},
	}
	d := NewDispatcher(DispatcherDeps{
		Repo:   repo,
		Sender: NewSender(repo, &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) { return 201, nil }}),
		Rooms:  fakeRoomReader{info: RoomInfo{Name: "geral"}},
	})

	accepted := 0
	dropped := 0
	for i := 0; i < queueCapacity+workerCount+20; i++ {
		if d.Enqueue(Job{Kind: KindChat, RoomID: uuid.New(), SenderID: uuid.New(), Body: "oi"}) {
			accepted++
			continue
		}
		dropped++
	}

	if dropped == 0 {
		t.Errorf("expected drops when queue is full, accepted=%d dropped=%d", accepted, dropped)
	}

	close(gate)
	d.Close(context.Background())
}

func TestDispatcher_CloseDrainsQueuedJobs(t *testing.T) {
	var delivered atomic.Int32
	repo := &fakePushRepo{
		listTargetsFn: func(context.Context, ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error) {
			return []ListPushTargetsForRoomRow{{Endpoint: "https://fcm.googleapis.com/fcm/send/a"}}, nil
		},
	}
	client := &fakePushClient{sendFn: func(_ context.Context, _ Target, payload []byte) (int, error) {
		var n Notification
		if err := json.Unmarshal(payload, &n); err != nil {
			t.Errorf("invalid payload json: %v", err)
		}
		delivered.Add(1)
		return 201, nil
	}}
	d := NewDispatcher(DispatcherDeps{
		Repo:   repo,
		Sender: NewSender(repo, client),
		Rooms:  fakeRoomReader{info: RoomInfo{Name: "geral"}},
	})

	for i := 0; i < 10; i++ {
		if !d.Enqueue(Job{Kind: KindChat, RoomID: uuid.New(), SenderID: uuid.New(), Body: "mensagem"}) {
			t.Fatalf("Enqueue %d dropped unexpectedly", i)
		}
	}

	d.Close(context.Background())

	if got := delivered.Load(); got != 10 {
		t.Errorf("delivered = %d, want 10", got)
	}
	if d.Enqueue(Job{Kind: KindChat, RoomID: uuid.New()}) {
		t.Errorf("Enqueue after Close returned true")
	}
}

func TestDispatcher_RespectsStaffOnlyAndVoiceParticipants(t *testing.T) {
	roomID := uuid.New()
	senderID := uuid.New()
	alice := uuid.New()
	var mu sync.Mutex
	var captured ListPushTargetsForRoomParams
	done := make(chan struct{}, 1)

	repo := &fakePushRepo{
		listTargetsFn: func(_ context.Context, arg ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error) {
			mu.Lock()
			captured = arg
			mu.Unlock()
			done <- struct{}{}
			return nil, nil
		},
	}
	d := NewDispatcher(DispatcherDeps{
		Repo:   repo,
		Sender: NewSender(repo, &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) { return 201, nil }}),
		Rooms:  fakeRoomReader{info: RoomInfo{Name: "staff-voice", StaffOnly: true, HasVoice: true}},
		Voice:  fakeVoiceReader{ids: []uuid.UUID{alice, senderID}},
	})
	defer d.Close(context.Background())

	d.Enqueue(Job{Kind: KindChat, RoomID: roomID, SenderID: senderID, Body: "oi"})

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for job")
	}

	mu.Lock()
	defer mu.Unlock()
	if captured.SenderID != senderID || !captured.StaffOnly || !captured.RestrictToUsers || len(captured.UserIds) != 2 {
		t.Errorf("captured params = %+v", captured)
	}
}

func TestDispatcher_VoiceRoomEmptyOrErrorSkipsBroadcast(t *testing.T) {
	for _, tc := range []struct {
		name  string
		voice fakeVoiceReader
	}{
		{name: "empty voice participants", voice: fakeVoiceReader{ids: nil}},
		{name: "voice snapshot error", voice: fakeVoiceReader{err: errors.New("redis down")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var listCalled atomic.Bool
			repo := &fakePushRepo{
				listTargetsFn: func(context.Context, ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error) {
					listCalled.Store(true)
					return nil, nil
				},
			}
			d := NewDispatcher(DispatcherDeps{
				Repo:   repo,
				Sender: NewSender(repo, &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) { return 201, nil }}),
				Rooms:  fakeRoomReader{info: RoomInfo{Name: "voice", HasVoice: true}},
				Voice:  tc.voice,
			})
			d.Enqueue(Job{Kind: KindChat, RoomID: uuid.New(), SenderID: uuid.New(), Body: "oi"})
			d.Close(context.Background())

			if listCalled.Load() {
				t.Errorf("ListPushTargetsForRoom called when voice room should have been skipped")
			}
		})
	}
}

func TestDispatcher_CloseCancelsInFlightTargetsAtDeadline(t *testing.T) {
	started := make(chan struct{})
	repo := &fakePushRepo{
		listTargetsFn: func(context.Context, ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error) {
			return []ListPushTargetsForRoomRow{{UserID: uuid.New(), Endpoint: "https://fcm.googleapis.com/fcm/send/slow"}}, nil
		},
	}
	client := &fakePushClient{sendFn: func(ctx context.Context, _ Target, _ []byte) (int, error) {
		close(started)
		<-ctx.Done()
		return 0, ctx.Err()
	}}
	d := NewDispatcher(DispatcherDeps{
		Repo:   repo,
		Sender: NewSender(repo, client),
		Rooms:  fakeRoomReader{info: RoomInfo{Name: "geral"}},
	})
	d.Enqueue(Job{Kind: KindChat, RoomID: uuid.New(), SenderID: uuid.New(), Body: "oi"})

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker never started delivery")
	}

	closeCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	d.Close(closeCtx)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Close took %s, expected cancellation near 50ms", elapsed)
	}
}
