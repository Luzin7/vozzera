package push

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakePushRepo struct {
	upsertFn        func(context.Context, UpsertPushSubscriptionParams) error
	deleteByOwnerFn func(context.Context, DeletePushSubscriptionByOwnerParams) error
	deleteByEndpFn  func(context.Context, string) error
	pruneFn         func(context.Context, string) (int64, error)
	listTargetsFn   func(context.Context, ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error)
	recordFailureFn func(context.Context, string) (int32, error)
	resetFailureFn  func(context.Context, string) error
}

func (f *fakePushRepo) UpsertPushSubscription(ctx context.Context, arg UpsertPushSubscriptionParams) error {
	if f.upsertFn != nil {
		return f.upsertFn(ctx, arg)
	}
	return nil
}

func (f *fakePushRepo) DeletePushSubscriptionByOwner(ctx context.Context, arg DeletePushSubscriptionByOwnerParams) error {
	if f.deleteByOwnerFn != nil {
		return f.deleteByOwnerFn(ctx, arg)
	}
	return nil
}

func (f *fakePushRepo) DeletePushSubscriptionByEndpoint(ctx context.Context, endpoint string) error {
	if f.deleteByEndpFn != nil {
		return f.deleteByEndpFn(ctx, endpoint)
	}
	return nil
}

func (f *fakePushRepo) PrunePushSubscription(ctx context.Context, endpoint string) (int64, error) {
	if f.pruneFn != nil {
		return f.pruneFn(ctx, endpoint)
	}
	return 0, nil
}

func (f *fakePushRepo) ListPushTargetsForRoom(ctx context.Context, arg ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error) {
	if f.listTargetsFn != nil {
		return f.listTargetsFn(ctx, arg)
	}
	return nil, nil
}

func (f *fakePushRepo) RecordPushFailure(ctx context.Context, endpoint string) (int32, error) {
	if f.recordFailureFn != nil {
		return f.recordFailureFn(ctx, endpoint)
	}
	return 0, nil
}

func (f *fakePushRepo) ResetPushFailure(ctx context.Context, endpoint string) error {
	if f.resetFailureFn != nil {
		return f.resetFailureFn(ctx, endpoint)
	}
	return nil
}

type fakePushClient struct {
	sendFn func(ctx context.Context, target Target, payload []byte) (int, error)
}

func (f *fakePushClient) Send(ctx context.Context, target Target, payload []byte) (int, error) {
	return f.sendFn(ctx, target, payload)
}

func TestSender_GoneAndNotFoundDeleteImmediately(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var deleted string
			repo := &fakePushRepo{
				deleteByEndpFn: func(_ context.Context, endpoint string) error {
					deleted = endpoint
					return nil
				},
			}
			client := &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) {
				return status, nil
			}}
			s := NewSender(repo, client)
			endpoint := "https://fcm.googleapis.com/fcm/send/gone"

			s.Deliver(context.Background(), Target{Endpoint: endpoint}, []byte(`{}`))

			if deleted != endpoint {
				t.Errorf("deleted = %q, want %q", deleted, endpoint)
			}
		})
	}
}

func TestSender_TransientFailureRecordsAndPrunesAtFive(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		sendErr   error
		failures  int32
		wantPrune bool
	}{
		{name: "429 below limit", status: http.StatusTooManyRequests, failures: 4, wantPrune: false},
		{name: "500 hits limit", status: http.StatusInternalServerError, failures: 5, wantPrune: true},
		{name: "transport err hits limit", sendErr: errors.New("timeout"), failures: 5, wantPrune: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var recorded, pruned string
			repo := &fakePushRepo{
				recordFailureFn: func(_ context.Context, endpoint string) (int32, error) {
					recorded = endpoint
					return tc.failures, nil
				},
				pruneFn: func(_ context.Context, endpoint string) (int64, error) {
					pruned = endpoint
					return 1, nil
				},
			}
			client := &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) {
				return tc.status, tc.sendErr
			}}
			s := NewSender(repo, client)
			endpoint := "https://fcm.googleapis.com/fcm/send/flaky"

			s.Deliver(context.Background(), Target{Endpoint: endpoint}, []byte(`{}`))

			if recorded != endpoint {
				t.Errorf("recorded = %q, want %q", recorded, endpoint)
			}
			if tc.wantPrune && pruned != endpoint {
				t.Errorf("pruned = %q, want %q", pruned, endpoint)
			}
			if !tc.wantPrune && pruned != "" {
				t.Errorf("pruned unexpectedly = %q", pruned)
			}
		})
	}
}

func TestSender_SuccessResetsFailureOnlyWhenNeeded(t *testing.T) {
	var resetCalled bool
	repo := &fakePushRepo{
		resetFailureFn: func(context.Context, string) error {
			resetCalled = true
			return nil
		},
	}
	client := &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) {
		return http.StatusCreated, nil
	}}
	s := NewSender(repo, client)
	endpoint := "https://fcm.googleapis.com/fcm/send/ok"

	s.Deliver(context.Background(), Target{Endpoint: endpoint, ConsecutiveFailures: 0}, []byte(`{}`))
	if resetCalled {
		t.Errorf("ResetPushFailure called when consecutive_failures == 0")
	}

	s.Deliver(context.Background(), Target{Endpoint: endpoint, ConsecutiveFailures: 2}, []byte(`{}`))
	if !resetCalled {
		t.Errorf("ResetPushFailure not called when consecutive_failures > 0")
	}
}

func TestSender_RejectsSSRFEndpointWithoutCallingClient(t *testing.T) {
	called := false
	repo := &fakePushRepo{}
	client := &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) {
		called = true
		return http.StatusCreated, nil
	}}
	s := NewSender(repo, client)

	s.Deliver(context.Background(), Target{Endpoint: "http://127.0.0.1/evil"}, []byte(`{}`))

	if called {
		t.Fatal("client called for SSRF endpoint")
	}
}

func TestTruncateBody_Max120Runes(t *testing.T) {
	long := strings.Repeat("á", 150)
	got := TruncateBody(long)
	if len([]rune(got)) != 120 {
		t.Errorf("len(runes) = %d, want 120", len([]rune(got)))
	}
}

func TestSender_GoneUsesOwnerDeleteAndSanitizesLogs(t *testing.T) {
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	ownerID := uuid.New()
	roomID := uuid.New()
	secretPath := "/fcm/send/super-secret-token"
	endpoint := "https://fcm.googleapis.com" + secretPath
	var deleted DeletePushSubscriptionByOwnerParams
	repo := &fakePushRepo{
		deleteByOwnerFn: func(_ context.Context, arg DeletePushSubscriptionByOwnerParams) error {
			deleted = arg
			return nil
		},
	}
	client := &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) {
		return http.StatusGone, nil
	}}
	s := NewSender(repo, client)

	s.Deliver(context.Background(), Target{UserID: ownerID, RoomID: roomID, Kind: KindChat, Endpoint: endpoint}, []byte(`{}`))

	if deleted.UserID != ownerID || deleted.Endpoint != endpoint {
		t.Errorf("deleted = %+v, want owner %s and endpoint", deleted, ownerID)
	}
	logged := buf.String()
	if strings.Contains(logged, secretPath) {
		t.Errorf("log leaked full endpoint path: %s", logged)
	}
	if !strings.Contains(logged, "host=fcm.googleapis.com") || !strings.Contains(logged, "kind=chat") || !strings.Contains(logged, "room_id="+roomID.String()) {
		t.Errorf("log missing metadata: %s", logged)
	}
}

func TestSender_CancelledContextDoesNotRecordFailureOrDelete(t *testing.T) {
	var mutated bool
	repo := &fakePushRepo{
		recordFailureFn: func(context.Context, string) (int32, error) {
			mutated = true
			return 1, nil
		},
		deleteByEndpFn: func(context.Context, string) error {
			mutated = true
			return nil
		},
		deleteByOwnerFn: func(context.Context, DeletePushSubscriptionByOwnerParams) error {
			mutated = true
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) {
		cancel()
		return 0, context.Canceled
	}}
	s := NewSender(repo, client)

	s.Deliver(ctx, Target{UserID: uuid.New(), RoomID: uuid.New(), Kind: KindChat, Endpoint: "https://fcm.googleapis.com/fcm/send/ok"}, []byte(`{}`))

	if mutated {
		t.Fatal("mutated subscription state when context was cancelled")
	}
}

func TestSender_FailureSanitizesURLError(t *testing.T) {
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	secretPath := "/fcm/send/secret-endpoint-token"
	endpoint := "https://fcm.googleapis.com" + secretPath
	repo := &fakePushRepo{
		recordFailureFn: func(context.Context, string) (int32, error) {
			return 1, nil
		},
	}
	client := &fakePushClient{sendFn: func(context.Context, Target, []byte) (int, error) {
		return 0, &url.Error{Op: "Post", URL: endpoint, Err: errors.New("dial timeout")}
	}}
	s := NewSender(repo, client)

	s.Deliver(context.Background(), Target{UserID: uuid.New(), RoomID: uuid.New(), Kind: KindChat, Endpoint: endpoint}, []byte(`{}`))

	logged := buf.String()
	if strings.Contains(logged, secretPath) {
		t.Errorf("log leaked endpoint URL: %s", logged)
	}
	if !strings.Contains(logged, "dial timeout") {
		t.Errorf("log missing unwrapped error cause: %s", logged)
	}
}

func TestBuildNotificationPayload(t *testing.T) {
	roomID := uuid.New()
	chatNotif := BuildNotification(Job{Kind: KindChat, RoomID: roomID, Title: "geral", Body: "oi"})
	if chatNotif.Tag != "room:"+roomID.String() || chatNotif.URL != "/?room="+roomID.String() || chatNotif.Kind != KindChat {
		t.Errorf("chat notif = %+v", chatNotif)
	}
	voiceNotif := BuildNotification(Job{Kind: KindVoice, RoomID: roomID, Title: "call", Body: "ana entrou"})
	if voiceNotif.Tag != "voice:"+roomID.String() || voiceNotif.URL != "/?room="+roomID.String() || voiceNotif.Kind != KindVoice {
		t.Errorf("voice notif = %+v", voiceNotif)
	}
	_ = time.Second
}
