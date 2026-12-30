package voice

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
)

type fakeVoiceTracker struct {
	joined         []TrackJoinedEvent
	left           []TrackLeftEvent
	finished       []TrackFinishedEvent
	gone           []TrackGoneEvent
	tracks         []TrackMediaEvent
	awayEntered    []TrackAwayEvent
	awayEnded      []TrackAwayEndedEvent
	reconciled     []TrackReconcileEvent
	joinErr        error
	leftErr        error
	finishedErr    error
	goneErr        error
	trackErr       error
	awayEnteredErr error
	awayEndedErr   error
	reconcileErr   error
}

func (f *fakeVoiceTracker) OnParticipantJoined(_ context.Context, ev TrackJoinedEvent) error {
	f.joined = append(f.joined, ev)
	return f.joinErr
}

func (f *fakeVoiceTracker) OnParticipantLeft(_ context.Context, ev TrackLeftEvent) error {
	f.left = append(f.left, ev)
	return f.leftErr
}

func (f *fakeVoiceTracker) OnRoomFinished(_ context.Context, ev TrackFinishedEvent) error {
	f.finished = append(f.finished, ev)
	return f.finishedErr
}

func (f *fakeVoiceTracker) OnRoomGone(_ context.Context, ev TrackGoneEvent) error {
	f.gone = append(f.gone, ev)
	return f.goneErr
}

func (f *fakeVoiceTracker) OnTrackState(_ context.Context, ev TrackMediaEvent) error {
	f.tracks = append(f.tracks, ev)
	return f.trackErr
}

func (f *fakeVoiceTracker) OnAwayEntered(_ context.Context, ev TrackAwayEvent) error {
	f.awayEntered = append(f.awayEntered, ev)
	return f.awayEnteredErr
}

func (f *fakeVoiceTracker) OnAwayEnded(_ context.Context, ev TrackAwayEndedEvent) error {
	f.awayEnded = append(f.awayEnded, ev)
	return f.awayEndedErr
}

func (f *fakeVoiceTracker) OnReconcileRoom(_ context.Context, ev TrackReconcileEvent) error {
	f.reconciled = append(f.reconciled, ev)
	return f.reconcileErr
}

func signedRawWebhook(t *testing.T, body string) *http.Request {
	t.Helper()
	sum := sha256.Sum256([]byte(body))
	token, err := auth.NewAccessToken(webhookKey, webhookSecret).
		SetSha256(base64.StdEncoding.EncodeToString(sum[:])).
		SetValidFor(time.Minute).
		ToJWT()
	if err != nil {
		t.Fatalf("ToJWT erro: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/voice/webhook", strings.NewReader(body))
	req.Header.Set("Authorization", token)
	return req
}

func TestLiveKitRoomLister_ExposSID(t *testing.T) {
	roomID := uuid.NewString()
	server, _ := newFakeLiveKitServer(t, []*livekit.Room{{Sid: "RM_abc123", Name: roomID, CreationTimeMs: 1_700_000_000_123}}, nil)
	lister := newLiveKitRoomListerWithClient(server.URL, webhookKey, webhookSecret, server.Client())

	rooms, err := lister.ListRooms(context.Background())

	if err != nil {
		t.Fatalf("ListRooms erro: %v", err)
	}
	if len(rooms) != 1 || rooms[0].SID != "RM_abc123" {
		t.Fatalf("rooms = %+v, want SID=RM_abc123", rooms)
	}
}

func TestWebhook_IdentityInvalidaRetorna200ELogaWarning(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{}
	handler, _ := newWebhookFixtureWithTracker(state, tracker)
	buf := captureLog(t)
	roomID := uuid.New()

	body := fmt.Sprintf(`{"event":"participant_joined","id":"EV_bad","createdAt":"1700000000","room":{"sid":"RM_1","name":%q},"participant":{"sid":"PA_bad","identity":"nao-e-uuid","name":"bot"}}`, roomID)
	status := serveWebhook(handler, signedRawWebhook(t, body))

	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if len(tracker.joined) != 0 {
		t.Fatalf("tracker.joined = %+v, want vazio", tracker.joined)
	}
	if !strings.Contains(buf.String(), "level=warn") || !strings.Contains(buf.String(), "nao-e-uuid") {
		t.Fatalf("log sem warning estruturado: %s", buf.String())
	}
}

func TestWebhook_FalhaNoTrackerNaoQuebraVoz(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{joinErr: errors.New("db down"), leftErr: errors.New("db down"), finishedErr: errors.New("db down")}
	handler, _ := newWebhookFixtureWithTracker(state, tracker)
	roomID, userID := uuid.New(), uuid.New()

	joinBody := fmt.Sprintf(`{"event":"participant_joined","id":"EV_1","createdAt":"1700000000","room":{"sid":"RM_9","name":%q},"participant":{"sid":"PA_1","identity":%q,"name":"alice"}}`, roomID, userID)
	leftBody := fmt.Sprintf(`{"event":"participant_left","id":"EV_2","createdAt":"1700000060","room":{"sid":"RM_9","name":%q},"participant":{"sid":"PA_1","identity":%q,"name":"alice"}}`, roomID, userID)
	finishBody := fmt.Sprintf(`{"event":"room_finished","id":"EV_3","createdAt":"1700000070","room":{"sid":"RM_9","name":%q}}`, roomID)

	if s := serveWebhook(handler, signedRawWebhook(t, joinBody)); s != http.StatusOK {
		t.Fatalf("join status = %d, want 200", s)
	}
	if s := serveWebhook(handler, signedRawWebhook(t, leftBody)); s != http.StatusOK {
		t.Fatalf("left status = %d, want 200", s)
	}
	if s := serveWebhook(handler, signedRawWebhook(t, finishBody)); s != http.StatusOK {
		t.Fatalf("finished status = %d, want 200", s)
	}
	if len(tracker.joined) != 1 || tracker.joined[0].RoomSID != "RM_9" {
		t.Fatalf("joined = %+v, want RoomSID=RM_9", tracker.joined)
	}
	if len(tracker.left) != 1 || tracker.left[0].RoomSID != "RM_9" {
		t.Fatalf("left = %+v, want RoomSID=RM_9", tracker.left)
	}
	if len(tracker.finished) != 1 || tracker.finished[0].RoomSID != "RM_9" {
		t.Fatalf("finished = %+v, want RoomSID=RM_9", tracker.finished)
	}
}

func TestWebhook_TrackPublishedCameraEScreenShare(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{}
	handler, _ := newWebhookFixtureWithTracker(state, tracker)
	roomID, userID := uuid.New(), uuid.New()

	camBody := fmt.Sprintf(`{"event":"track_published","id":"EV_c","createdAt":"1700000010","room":{"sid":"RM_c","name":%q},"participant":{"sid":"PA_c","identity":%q,"name":"alice"},"track":{"source":"CAMERA"}}`, roomID, userID)
	shareBody := fmt.Sprintf(`{"event":"track_unpublished","id":"EV_s","createdAt":"1700000020","room":{"sid":"RM_c","name":%q},"participant":{"sid":"PA_c","identity":%q,"name":"alice"},"track":{"source":"SCREEN_SHARE"}}`, roomID, userID)

	if s := serveWebhook(handler, signedRawWebhook(t, camBody)); s != http.StatusOK {
		t.Fatalf("camera status = %d, want 200", s)
	}
	if s := serveWebhook(handler, signedRawWebhook(t, shareBody)); s != http.StatusOK {
		t.Fatalf("share status = %d, want 200", s)
	}
	if len(tracker.tracks) != 2 {
		t.Fatalf("tracks = %+v, want 2", tracker.tracks)
	}
	if tracker.tracks[0].Kind != TrackKindCamera || !tracker.tracks[0].Active {
		t.Errorf("track[0] = %+v", tracker.tracks[0])
	}
	if tracker.tracks[1].Kind != TrackKindScreenShare || tracker.tracks[1].Active {
		t.Errorf("track[1] = %+v", tracker.tracks[1])
	}
}

func TestWebhook_FalhaNoTrackStateLogaERetorna200(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{trackErr: errors.New("tracking fora")}
	handler, _ := newWebhookFixtureWithTracker(state, tracker)
	buf := captureLog(t)
	roomID, userID := uuid.New(), uuid.New()
	body := fmt.Sprintf(`{"event":"track_published","id":"EV_c","createdAt":"1700000010","room":{"sid":"RM_c","name":%q},"participant":{"sid":"PA_c","identity":%q,"name":"alice"},"track":{"source":"CAMERA"}}`, roomID, userID)

	status := serveWebhook(handler, signedRawWebhook(t, body))

	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if !strings.Contains(buf.String(), "voice.tracking level=warn step=track_state") || !strings.Contains(buf.String(), "tracking fora") {
		t.Fatalf("log = %q, want falha de tracking registrada", buf.String())
	}
}

func TestHydratePresenceService_HookChamaOnReconcileRoomComRoomSID(t *testing.T) {
	state := newTestState()
	roomID, userID := uuid.New(), uuid.New()
	tracker := &fakeVoiceTracker{}
	lister := &fakeRoomLister{
		rooms:        []LiveKitRoom{{SID: "RM_hydrate", Name: roomID.String(), CreatedAt: time.UnixMilli(sessionCreatedMs)}},
		participants: map[string][]Participant{roomID.String(): {participantOf(userID, "sid-a")}},
	}
	service := NewHydratePresenceService(lister, state, &lockedPublisher{}, tracker)

	if err := service.Execute(context.Background()); err != nil {
		t.Fatalf("Execute erro: %v", err)
	}
	if len(tracker.reconciled) != 1 {
		t.Fatalf("reconciled = %+v, want 1", tracker.reconciled)
	}
	ev := tracker.reconciled[0]
	if ev.RoomSID != "RM_hydrate" || ev.RoomID != roomID {
		t.Fatalf("ev = %+v, want RoomSID=RM_hydrate RoomID=%s", ev, roomID)
	}
	if len(ev.Participants) != 1 || ev.Participants[0].SID != "sid-a" || ev.Participants[0].UserID != userID {
		t.Fatalf("participants = %+v, want sid-a do usuário", ev.Participants)
	}
	if len(tracker.gone) != 0 {
		t.Fatalf("gone = %+v, want vazio em sala com participantes", tracker.gone)
	}
}

func TestHydratePresenceService_HookChamaOnRoomGoneQuandoSalaVaziaConfirmada(t *testing.T) {
	state := newTestState()
	roomID := uuid.New()
	tracker := &fakeVoiceTracker{}
	lister := &fakeRoomLister{
		rooms:        []LiveKitRoom{{SID: "RM_empty", Name: roomID.String(), CreatedAt: time.UnixMilli(sessionCreatedMs)}},
		participants: map[string][]Participant{},
	}
	service := NewHydratePresenceService(lister, state, &lockedPublisher{}, tracker)

	for cycle := range 2 {
		if err := service.Execute(context.Background()); err != nil {
			t.Fatalf("Execute ciclo %d erro: %v", cycle, err)
		}
	}
	if len(tracker.gone) != 1 {
		t.Fatalf("gone = %+v, want 1", tracker.gone)
	}
	if tracker.gone[0].RoomSID != "RM_empty" || tracker.gone[0].RoomID != roomID {
		t.Fatalf("gone[0] = %+v, want RoomSID=RM_empty RoomID=%s", tracker.gone[0], roomID)
	}
}

func TestHydratePresenceService_HookChamaOnRoomGoneAoSweepSalaAusente(t *testing.T) {
	state := newTestState()
	roomID, userID := uuid.New(), uuid.New()
	mustJoin(t, state, roomID, participantOf(userID, "sid-a"), at(0))
	tracker := &fakeVoiceTracker{}
	lister := &fakeRoomLister{participants: map[string][]Participant{}}
	service := NewHydratePresenceService(lister, state, &lockedPublisher{}, tracker)

	for cycle := range 2 {
		if err := service.Execute(context.Background()); err != nil {
			t.Fatalf("Execute ciclo %d erro: %v", cycle, err)
		}
	}
	if len(tracker.gone) != 1 {
		t.Fatalf("gone = %+v, want 1", tracker.gone)
	}
	if tracker.gone[0].RoomID != roomID || tracker.gone[0].RoomSID != "" {
		t.Fatalf("gone[0] = %+v, want RoomID=%s sem SID", tracker.gone[0], roomID)
	}
}

func TestHydratePresenceService_FalhaNoTrackerLogaEMantemSucesso(t *testing.T) {
	state := newTestState()
	roomID, userID := uuid.New(), uuid.New()
	tracker := &fakeVoiceTracker{reconcileErr: errors.New("tracking fora")}
	lister := &fakeRoomLister{
		rooms:        []LiveKitRoom{{SID: "RM_fail", Name: roomID.String(), CreatedAt: time.UnixMilli(sessionCreatedMs)}},
		participants: map[string][]Participant{roomID.String(): {participantOf(userID, "sid-a")}},
	}
	service := NewHydratePresenceService(lister, state, &lockedPublisher{}, tracker)
	buf := captureLog(t)

	err := service.Execute(context.Background())

	if err != nil {
		t.Fatalf("Execute erro = %v, want nil (tracking é não bloqueante)", err)
	}
	if !strings.Contains(buf.String(), "voice.tracking level=warn step=reconcile_room") || !strings.Contains(buf.String(), "tracking fora") {
		t.Fatalf("log = %q, want falha de reconcile registrada", buf.String())
	}
}

func TestHydratePresenceService_FalhaNoGoneTrackerLogaEMantemSucesso(t *testing.T) {
	state := newTestState()
	roomID := uuid.New()
	tracker := &fakeVoiceTracker{goneErr: errors.New("tracking fora")}
	lister := &fakeRoomLister{
		rooms:        []LiveKitRoom{{SID: "RM_gonefail", Name: roomID.String(), CreatedAt: time.UnixMilli(sessionCreatedMs)}},
		participants: map[string][]Participant{},
	}
	service := NewHydratePresenceService(lister, state, &lockedPublisher{}, tracker)
	buf := captureLog(t)

	for cycle := range 2 {
		if err := service.Execute(context.Background()); err != nil {
			t.Fatalf("Execute ciclo %d erro: %v", cycle, err)
		}
	}
	if !strings.Contains(buf.String(), "voice.tracking level=warn step=room_empty") || !strings.Contains(buf.String(), "tracking fora") {
		t.Fatalf("log = %q, want falha de room_empty registrada", buf.String())
	}
}

func TestEnterAwayService_HookChamaOnAwayEntered(t *testing.T) {
	state := newTestState()
	publisher := &lockedPublisher{}
	tracker := &fakeVoiceTracker{}
	roomID, _ := joinedRoom(t, state)
	in := enterInput(roomID)
	mustJoin(t, state, roomID, participantOf(in.UserID, "sid-away"), at(0))

	err := NewEnterAwayService(state, fakeRoomAuthorizer{}, publisher, tracker).Execute(context.Background(), in)

	if err != nil {
		t.Fatalf("Execute erro: %v", err)
	}
	if len(tracker.awayEntered) != 1 {
		t.Fatalf("awayEntered = %+v, want 1", tracker.awayEntered)
	}
	ev := tracker.awayEntered[0]
	if ev.RoomID != roomID || ev.UserID != in.UserID || ev.ParticipantSID != "sid-away" {
		t.Fatalf("ev = %+v, want room=%s user=%s sid=sid-away", ev, roomID, in.UserID)
	}
}

func TestEnterAwayService_FalhaNoTrackerLogaEMantemSucesso(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{awayEnteredErr: errors.New("tracking fora")}
	roomID, _ := joinedRoom(t, state)
	in := enterInput(roomID)
	mustJoin(t, state, roomID, participantOf(in.UserID, "sid-away"), at(0))
	buf := captureLog(t)

	err := NewEnterAwayService(state, fakeRoomAuthorizer{}, &lockedPublisher{}, tracker).Execute(context.Background(), in)

	if err != nil {
		t.Fatalf("Execute erro = %v, want nil", err)
	}
	if !strings.Contains(buf.String(), "voice.tracking level=warn step=away_entered") || !strings.Contains(buf.String(), "tracking fora") {
		t.Fatalf("log = %q, want falha de away_entered registrada", buf.String())
	}
}

func TestLeaveAwayService_HookChamaOnAwayEnded(t *testing.T) {
	state := newTestState()
	publisher := &lockedPublisher{}
	tracker := &fakeVoiceTracker{}
	roomID, _ := joinedRoom(t, state)
	in := enterInput(roomID)
	mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: in.UserID, Username: "alice", Since: at(0), Owner: in.Owner})

	err := NewLeaveAwayService(state, publisher, tracker).Execute(context.Background(), LeaveAwayInput{UserID: in.UserID})

	if err != nil {
		t.Fatalf("Execute erro: %v", err)
	}
	if len(tracker.awayEnded) != 1 || tracker.awayEnded[0].RoomID != roomID || tracker.awayEnded[0].UserID != in.UserID {
		t.Fatalf("awayEnded = %+v, want room=%s user=%s", tracker.awayEnded, roomID, in.UserID)
	}
}

func TestLeaveAwayService_FalhaNoTrackerLogaEMantemSucesso(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{awayEndedErr: errors.New("tracking fora")}
	roomID, _ := joinedRoom(t, state)
	in := enterInput(roomID)
	mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: in.UserID, Username: "alice", Since: at(0), Owner: in.Owner})
	buf := captureLog(t)

	err := NewLeaveAwayService(state, &lockedPublisher{}, tracker).Execute(context.Background(), LeaveAwayInput{UserID: in.UserID})

	if err != nil {
		t.Fatalf("Execute erro = %v, want nil", err)
	}
	if !strings.Contains(buf.String(), "voice.tracking level=warn step=away_ended") || !strings.Contains(buf.String(), "tracking fora") {
		t.Fatalf("log = %q, want falha de away_ended registrada", buf.String())
	}
}

func TestReleaseAwayService_HookChamaOnAwayEnded(t *testing.T) {
	state := newTestState()
	publisher := &lockedPublisher{}
	tracker := &fakeVoiceTracker{}
	roomID, _ := joinedRoom(t, state)
	in := enterInput(roomID)
	mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: in.UserID, Username: "alice", Since: at(0), Owner: in.Owner})

	err := NewReleaseAwayService(state, publisher, tracker).Execute(context.Background(), ReleaseAwayInput{UserID: in.UserID, Owner: in.Owner})

	if err != nil {
		t.Fatalf("Execute erro: %v", err)
	}
	if len(tracker.awayEnded) != 1 || tracker.awayEnded[0].RoomID != roomID || tracker.awayEnded[0].UserID != in.UserID {
		t.Fatalf("awayEnded = %+v, want room=%s user=%s", tracker.awayEnded, roomID, in.UserID)
	}
}

func TestReleaseAwayService_FalhaNoTrackerLogaEMantemSucesso(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{awayEndedErr: errors.New("tracking fora")}
	roomID, _ := joinedRoom(t, state)
	in := enterInput(roomID)
	mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: in.UserID, Username: "alice", Since: at(0), Owner: in.Owner})
	buf := captureLog(t)

	err := NewReleaseAwayService(state, &lockedPublisher{}, tracker).Execute(context.Background(), ReleaseAwayInput{UserID: in.UserID, Owner: in.Owner})

	if err != nil {
		t.Fatalf("Execute erro = %v, want nil", err)
	}
	if !strings.Contains(buf.String(), "voice.tracking level=warn step=away_ended") || !strings.Contains(buf.String(), "tracking fora") {
		t.Fatalf("log = %q, want falha de away_ended registrada", buf.String())
	}
}

func TestSweepAwayService_HookChamaOnAwayEnded(t *testing.T) {
	state := newTestState()
	publisher := &lockedPublisher{}
	tracker := &fakeVoiceTracker{}
	roomID, _ := joinedRoom(t, state)
	entryUser := uuid.New()
	deadInstance := uuid.New()
	mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: entryUser, Username: "alice", Since: at(0), Owner: AwayOwner{InstanceID: deadInstance, ConnID: uuid.New()}})

	err := NewSweepAwayService(state, publisher, tracker).Execute(context.Background())

	if err != nil {
		t.Fatalf("Execute erro: %v", err)
	}
	if len(tracker.awayEnded) != 1 || tracker.awayEnded[0].RoomID != roomID || tracker.awayEnded[0].UserID != entryUser {
		t.Fatalf("awayEnded = %+v, want room=%s user=%s", tracker.awayEnded, roomID, entryUser)
	}
}

func TestSweepAwayService_FalhaNoTrackerLogaEMantemSucesso(t *testing.T) {
	state := newTestState()
	tracker := &fakeVoiceTracker{awayEndedErr: errors.New("tracking fora")}
	roomID, _ := joinedRoom(t, state)
	deadInstance := uuid.New()
	mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: uuid.New(), Username: "alice", Since: at(0), Owner: AwayOwner{InstanceID: deadInstance, ConnID: uuid.New()}})
	buf := captureLog(t)

	err := NewSweepAwayService(state, &lockedPublisher{}, tracker).Execute(context.Background())

	if err != nil {
		t.Fatalf("Execute erro = %v, want nil", err)
	}
	if !strings.Contains(buf.String(), "voice.tracking level=warn step=away_ended") || !strings.Contains(buf.String(), "tracking fora") {
		t.Fatalf("log = %q, want falha de away_ended registrada", buf.String())
	}
}

type blockingAwayTracker struct {
	fakeVoiceTracker
	calls     int
	delay     time.Duration
	deadlines []time.Time
}

func (t *blockingAwayTracker) OnAwayEnded(ctx context.Context, ev TrackAwayEndedEvent) error {
	t.calls++
	if d, ok := ctx.Deadline(); ok {
		t.deadlines = append(t.deadlines, d)
	}
	select {
	case <-time.After(t.delay):
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func TestSweepAwayService_BatchDeadlineLimitaLoopDeTracking(t *testing.T) {
	state := newTestState()
	roomID, _ := joinedRoom(t, state)
	deadInstance := uuid.New()
	for range 5 {
		mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: uuid.New(), Username: "alice", Since: at(0), Owner: AwayOwner{InstanceID: deadInstance, ConnID: uuid.New()}})
	}
	tracker := &blockingAwayTracker{delay: 25 * time.Millisecond}
	svc := NewSweepAwayService(state, &lockedPublisher{}, tracker)
	if svc.batchTimeout != 15*time.Second {
		t.Fatalf("batchTimeout = %v, want 15s", svc.batchTimeout)
	}
	svc.batchTimeout = 40 * time.Millisecond
	buf := captureLog(t)

	start := time.Now()
	err := svc.Execute(context.Background())

	if err != nil {
		t.Fatalf("Execute erro = %v, want nil", err)
	}
	if tracker.calls >= 5 {
		t.Fatalf("calls = %d, want < 5 com batch deadline de 40ms", tracker.calls)
	}
	if len(tracker.deadlines) != tracker.calls || len(tracker.deadlines) == 0 {
		t.Fatalf("deadlines = %v, want %d (>0)", tracker.deadlines, tracker.calls)
	}
	for i, d := range tracker.deadlines {
		if d.After(start.Add(sweepAwayTrackingTimeout + 100*time.Millisecond)) {
			t.Fatalf("deadlines[%d] = %v excede limite de %v", i, d, sweepAwayTrackingTimeout)
		}
	}
	if !strings.Contains(buf.String(), "step=away_ended_batch") || !strings.Contains(buf.String(), "remaining=") {
		t.Fatalf("log = %q, want step=away_ended_batch com remaining=", buf.String())
	}
}

type orderRecordingPublisher struct {
	events *[]string
}

func (p *orderRecordingPublisher) Publish(_ context.Context, _ realtime.Topic, _ realtime.Envelope) error {
	*p.events = append(*p.events, "publish")
	return nil
}

type orderRecordingTracker struct {
	fakeVoiceTracker
	events *[]string
}

func (t *orderRecordingTracker) OnParticipantJoined(_ context.Context, ev TrackJoinedEvent) error {
	*t.events = append(*t.events, "track")
	return t.fakeVoiceTracker.OnParticipantJoined(context.Background(), ev)
}

func (t *orderRecordingTracker) OnParticipantLeft(_ context.Context, ev TrackLeftEvent) error {
	*t.events = append(*t.events, "track")
	return t.fakeVoiceTracker.OnParticipantLeft(context.Background(), ev)
}

func (t *orderRecordingTracker) OnRoomFinished(_ context.Context, ev TrackFinishedEvent) error {
	*t.events = append(*t.events, "track")
	return t.fakeVoiceTracker.OnRoomFinished(context.Background(), ev)
}

func (t *orderRecordingTracker) OnAwayEntered(_ context.Context, ev TrackAwayEvent) error {
	*t.events = append(*t.events, "track")
	return t.fakeVoiceTracker.OnAwayEntered(context.Background(), ev)
}

func (t *orderRecordingTracker) OnAwayEnded(_ context.Context, ev TrackAwayEndedEvent) error {
	*t.events = append(*t.events, "track")
	return t.fakeVoiceTracker.OnAwayEnded(context.Background(), ev)
}

func assertPublishBeforeTrack(t *testing.T, events []string) {
	t.Helper()
	firstTrack := -1
	lastPublish := -1
	for i, ev := range events {
		if ev == "track" && firstTrack == -1 {
			firstTrack = i
		}
		if ev == "publish" {
			lastPublish = i
		}
	}
	if firstTrack == -1 || lastPublish == -1 {
		t.Fatalf("events = %v, esperava ao menos um publish e um track", events)
	}
	if lastPublish > firstTrack {
		t.Fatalf("events = %v, publish ocorreu após track", events)
	}
}

func TestWebhook_PublicaAntesDeTracking(t *testing.T) {
	t.Run("joined", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, userID := joinedRoomWithAwayUser(t, state, 1_700_000_000_000)
		handler := NewWebhookHandler(webhookKey, webhookSecret, state, &orderRecordingPublisher{events: &events}, NewRecentLeaves(), &orderRecordingTracker{events: &events})
		serveWebhook(handler, signedWebhookRequest(t, joinedSpec(roomID, userID, "sid-back", 1_700_000_000)))
		assertPublishBeforeTrack(t, events)
	})
	t.Run("left", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, userID := uuid.New(), uuid.New()
		mustJoin(t, state, roomID, participantOf(userID, "sid-a"), at(0))
		handler := NewWebhookHandler(webhookKey, webhookSecret, state, &orderRecordingPublisher{events: &events}, NewRecentLeaves(), &orderRecordingTracker{events: &events})
		serveWebhook(handler, signedWebhookRequest(t, webhookEventSpec{event: "participant_left", eventID: "EV_l", roomID: roomID, userID: userID, sid: "sid-a", createdAt: 1_700_000_100}))
		assertPublishBeforeTrack(t, events)
	})
	t.Run("finished", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, _ := joinedRoomWithAwayUser(t, state, 1_700_000_000_000)
		handler := NewWebhookHandler(webhookKey, webhookSecret, state, &orderRecordingPublisher{events: &events}, NewRecentLeaves(), &orderRecordingTracker{events: &events})
		serveWebhook(handler, signedWebhookRequest(t, webhookEventSpec{event: "room_finished", eventID: "EV_f", roomID: roomID, userID: uuid.New(), sid: "x", createdAt: 1_700_000_200}))
		assertPublishBeforeTrack(t, events)
	})
}

func TestLeaveVoiceEAway_PublicaAntesDeTracking(t *testing.T) {
	t.Run("leave_voice", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, userID := uuid.New(), uuid.New()
		mustJoin(t, state, roomID, participantOf(userID, "sid-a"), at(0))
		svc := NewLeaveVoiceService(state, &orderRecordingPublisher{events: &events}, NewRecentLeaves(), &orderRecordingTracker{events: &events})
		if err := svc.Execute(context.Background(), LeaveVoiceInput{RoomID: roomID, UserID: userID, SID: "sid-a"}); err != nil {
			t.Fatal(err)
		}
		assertPublishBeforeTrack(t, events)
	})
	t.Run("enter_away", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, _ := joinedRoom(t, state)
		in := enterInput(roomID)
		mustJoin(t, state, roomID, participantOf(in.UserID, "sid-a"), at(0))
		svc := NewEnterAwayService(state, fakeRoomAuthorizer{}, &orderRecordingPublisher{events: &events}, &orderRecordingTracker{events: &events})
		if err := svc.Execute(context.Background(), in); err != nil {
			t.Fatal(err)
		}
		assertPublishBeforeTrack(t, events)
	})
	t.Run("leave_away", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, _ := joinedRoom(t, state)
		in := enterInput(roomID)
		mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: in.UserID, Username: "alice", Since: at(0), Owner: in.Owner})
		svc := NewLeaveAwayService(state, &orderRecordingPublisher{events: &events}, &orderRecordingTracker{events: &events})
		if err := svc.Execute(context.Background(), LeaveAwayInput{UserID: in.UserID}); err != nil {
			t.Fatal(err)
		}
		assertPublishBeforeTrack(t, events)
	})
	t.Run("release_away", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, _ := joinedRoom(t, state)
		in := enterInput(roomID)
		mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: in.UserID, Username: "alice", Since: at(0), Owner: in.Owner})
		svc := NewReleaseAwayService(state, &orderRecordingPublisher{events: &events}, &orderRecordingTracker{events: &events})
		if err := svc.Execute(context.Background(), ReleaseAwayInput{UserID: in.UserID, Owner: in.Owner}); err != nil {
			t.Fatal(err)
		}
		assertPublishBeforeTrack(t, events)
	})
	t.Run("sweep_away", func(t *testing.T) {
		var events []string
		state := newTestState()
		roomID, _ := joinedRoom(t, state)
		mustEnterAway(t, state, AwayEntry{RoomID: roomID, UserID: uuid.New(), Username: "alice", Since: at(0), Owner: AwayOwner{InstanceID: uuid.New(), ConnID: uuid.New()}})
		svc := NewSweepAwayService(state, &orderRecordingPublisher{events: &events}, &orderRecordingTracker{events: &events})
		if err := svc.Execute(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertPublishBeforeTrack(t, events)
	})
}
