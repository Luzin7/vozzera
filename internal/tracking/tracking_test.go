package tracking

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

type memoryActiveStateStore struct {
	mu      sync.Mutex
	states  map[string]map[string]time.Time
	awaySID map[uuid.UUID]string
}

func newMemoryActiveStateStore() *memoryActiveStateStore {
	return &memoryActiveStateStore{
		states:  make(map[string]map[string]time.Time),
		awaySID: make(map[uuid.UUID]string),
	}
}

func (m *memoryActiveStateStore) StartState(_ context.Context, participantSID, field string, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fields, ok := m.states[participantSID]
	if !ok {
		fields = make(map[string]time.Time)
		m.states[participantSID] = fields
	}
	if _, exists := fields[field]; exists {
		return false, nil
	}
	fields[field] = at.UTC()
	return true, nil
}

func (m *memoryActiveStateStore) StopState(_ context.Context, participantSID, field string, _ time.Time) (time.Time, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fields, ok := m.states[participantSID]
	if !ok {
		return time.Time{}, false, nil
	}
	startedAt, exists := fields[field]
	if !exists {
		return time.Time{}, false, nil
	}
	delete(fields, field)
	return startedAt, true, nil
}

func (m *memoryActiveStateStore) PeekAll(_ context.Context, participantSID string) (ActiveStateSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fields := m.states[participantSID]
	var snap ActiveStateSnapshot
	if t, ok := fields[FieldScreenShareStartedAt]; ok {
		v := t
		snap.ScreenShareStartedAt = &v
	}
	if t, ok := fields[FieldCameraStartedAt]; ok {
		v := t
		snap.CameraStartedAt = &v
	}
	if t, ok := fields[FieldAwayStartedAt]; ok {
		v := t
		snap.AwayStartedAt = &v
	}
	return snap, nil
}

func (m *memoryActiveStateStore) ClearAll(_ context.Context, participantSID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.states, participantSID)
	return nil
}

func (m *memoryActiveStateStore) SetAwayParticipant(_ context.Context, userID uuid.UUID, participantSID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.awaySID[userID] = participantSID
	return nil
}

func (m *memoryActiveStateStore) PopAwayParticipant(_ context.Context, userID uuid.UUID) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sid, ok := m.awaySID[userID]
	if !ok {
		return "", false, nil
	}
	delete(m.awaySID, userID)
	return sid, true, nil
}

type failingStateStore struct {
	*memoryActiveStateStore
	peekErr  error
	clearErr error
}

func (f *failingStateStore) PeekAll(ctx context.Context, participantSID string) (ActiveStateSnapshot, error) {
	if f.peekErr != nil {
		return ActiveStateSnapshot{}, f.peekErr
	}
	return f.memoryActiveStateStore.PeekAll(ctx, participantSID)
}

func (f *failingStateStore) ClearAll(ctx context.Context, participantSID string) error {
	if f.clearErr != nil {
		return f.clearErr
	}
	return f.memoryActiveStateStore.ClearAll(ctx, participantSID)
}

func captureTrackingLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := log.Default().Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &buf
}

type fakeRepository struct {
	upsertErr         error
	closeErr          error
	closeErrBySID     map[string]error
	accumulateErr     error
	listByRoomSIDErr  error
	listByRoomIDErr   error
	closeRoomErr      error
	closeRoomByIDErr  error
	tzErr             error
	appOpenErr        error
	openSIDsByRoomSID map[string][]string
	openSIDsByRoomID  map[uuid.UUID][]string
	upserted          []ParticipationInsert
	closed            []CloseParticipationParams
	activities        []ActivityDelta
	appOpens          []string
	updatedTZ         string
	closeRes          CloseParticipationResult
	accumulated       []DurationUpdate
	closedRooms       []string
	closedRoomsByID   []uuid.UUID
}

func (f *fakeRepository) UpsertRoomAndParticipation(_ context.Context, _ RoomSessionUpsert, part ParticipationInsert) error {
	if f.upsertErr != nil {
		return f.upsertErr
	}
	f.upserted = append(f.upserted, part)
	return nil
}

func (f *fakeRepository) CloseParticipationAndRecordCopresence(_ context.Context, params CloseParticipationParams) (CloseParticipationResult, error) {
	if err, ok := f.closeErrBySID[params.LiveKitParticipantSID]; ok {
		return CloseParticipationResult{}, err
	}
	if f.closeErr != nil {
		return CloseParticipationResult{}, f.closeErr
	}
	f.closed = append(f.closed, params)
	return f.closeRes, nil
}

func (f *fakeRepository) AccumulateDurations(_ context.Context, update DurationUpdate) error {
	if f.accumulateErr != nil {
		return f.accumulateErr
	}
	f.accumulated = append(f.accumulated, update)
	return nil
}

func (f *fakeRepository) ListOpenParticipationSIDsByRoomSID(_ context.Context, roomSID string) ([]string, error) {
	if f.listByRoomSIDErr != nil {
		return nil, f.listByRoomSIDErr
	}
	return f.openSIDsByRoomSID[roomSID], nil
}

func (f *fakeRepository) ListOpenParticipationSIDsByRoomID(_ context.Context, roomID uuid.UUID) ([]string, error) {
	if f.listByRoomIDErr != nil {
		return nil, f.listByRoomIDErr
	}
	return f.openSIDsByRoomID[roomID], nil
}

func (f *fakeRepository) CloseRoomSession(_ context.Context, roomSID string, _ time.Time, _ string) error {
	if f.closeRoomErr != nil {
		return f.closeRoomErr
	}
	f.closedRooms = append(f.closedRooms, roomSID)
	return nil
}

func (f *fakeRepository) CloseOpenRoomSessionsByRoomID(_ context.Context, roomID uuid.UUID, _ time.Time, _ string) error {
	if f.closeRoomByIDErr != nil {
		return f.closeRoomByIDErr
	}
	f.closedRoomsByID = append(f.closedRoomsByID, roomID)
	return nil
}

func (f *fakeRepository) UpsertActivityAdd(_ context.Context, delta ActivityDelta) error {
	f.activities = append(f.activities, delta)
	return nil
}

func (f *fakeRepository) UpsertActivityAppOpen(_ context.Context, _ time.Time, _ uuid.UUID, metric string) error {
	if f.appOpenErr != nil {
		return f.appOpenErr
	}
	f.appOpens = append(f.appOpens, metric)
	return nil
}

func (f *fakeRepository) UpdateUserTimezone(_ context.Context, _ uuid.UUID, tz string) error {
	if f.tzErr != nil {
		return f.tzErr
	}
	f.updatedTZ = tz
	return nil
}

func TestSplitByUTCDay_CruzamentoMeiaNoiteUTC(t *testing.T) {
	start := time.Date(2026, 12, 31, 23, 50, 0, 0, time.UTC)
	end := time.Date(2027, 1, 1, 0, 20, 0, 0, time.UTC)

	got := SplitByUTCDay(start, end)

	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].DayUTC.Format("2006-01-02") != "2026-12-31" || got[0].Seconds != 600 {
		t.Errorf("day 0 = %+v, want 2026-12-31 600s", got[0])
	}
	if got[1].DayUTC.Format("2006-01-02") != "2027-01-01" || got[1].Seconds != 1200 {
		t.Errorf("day 1 = %+v, want 2027-01-01 1200s", got[1])
	}
}

func TestCanonicalPair_OrdenaSempreAMenorQueB(t *testing.T) {
	a := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	b := uuid.MustParse("00000000-0000-0000-0000-000000000002")

	x1, y1, ok1 := CanonicalPair(a, b)
	x2, y2, ok2 := CanonicalPair(b, a)
	_, _, okSame := CanonicalPair(a, a)

	if !ok1 || !ok2 || x1 != a || y1 != b || x2 != a || y2 != b {
		t.Fatalf("pairs = (%s,%s,%v) (%s,%s,%v)", x1, y1, ok1, x2, y2, ok2)
	}
	if okSame {
		t.Fatal("esperava false para o mesmo usuário")
	}
}

func TestService_ClosePreservaEstadoKVQuandoDBFalha(t *testing.T) {
	repo := &fakeRepository{closeErr: errors.New("db timeout")}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	_, _ = store.StartState(context.Background(), "PA_1", FieldScreenShareStartedAt, start)

	err := svc.RecordParticipantLeft(context.Background(), ParticipantLeftInput{
		ParticipantSID: "PA_1",
		At:             start.Add(2 * time.Minute),
		CloseSource:    CloseSourceWebhook,
	})
	if err == nil {
		t.Fatal("esperava erro do repositório")
	}
	snap, _ := store.PeekAll(context.Background(), "PA_1")
	if snap.ScreenShareStartedAt == nil {
		t.Fatal("estado em andamento não deveria ser apagado quando DB falha")
	}
}

func TestService_TrackStateRegistraInicioESegundosPorDiaUTC(t *testing.T) {
	repo := &fakeRepository{}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	userID, roomID := uuid.New(), uuid.New()
	start := time.Date(2026, 12, 31, 23, 55, 0, 0, time.UTC)
	end := time.Date(2027, 1, 1, 0, 5, 0, 0, time.UTC)

	if err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_1",
		RoomID:         roomID,
		UserID:         userID,
		Kind:           TrackKindScreenShare,
		Active:         true,
		At:             start,
	}); err != nil {
		t.Fatalf("start erro: %v", err)
	}
	if err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_1",
		RoomID:         roomID,
		UserID:         userID,
		Kind:           TrackKindScreenShare,
		Active:         false,
		At:             end,
	}); err != nil {
		t.Fatalf("stop erro: %v", err)
	}

	if len(repo.activities) != 3 {
		t.Fatalf("activities = %+v, want 3 (started + 2 days)", repo.activities)
	}
	if repo.activities[0].Metric != MetricScreenShareStarted || repo.activities[0].Value != 1 {
		t.Errorf("activity[0] = %+v", repo.activities[0])
	}
	if repo.activities[1].Metric != MetricScreenShareSeconds || repo.activities[1].Value != 300 || repo.activities[1].DayUTC.Format("2006-01-02") != "2026-12-31" {
		t.Errorf("activity[1] = %+v", repo.activities[1])
	}
	if repo.activities[2].Metric != MetricScreenShareSeconds || repo.activities[2].Value != 300 || repo.activities[2].DayUTC.Format("2006-01-02") != "2027-01-01" {
		t.Errorf("activity[2] = %+v", repo.activities[2])
	}
}

func TestService_RecordAppOpenRejeitaPlataformaInvalida(t *testing.T) {
	svc := NewService(&fakeRepository{}, newMemoryActiveStateStore())
	if _, err := svc.RecordAppOpen(context.Background(), uuid.New(), "mobile"); err == nil {
		t.Fatal("esperava erro para plataforma inválida")
	}
}

func TestService_UpdateTimezoneValidaSemForcarSaoPaulo(t *testing.T) {
	repo := &fakeRepository{}
	svc := NewService(repo, newMemoryActiveStateStore())
	for _, tz := range []string{"UTC", "America/Sao_Paulo", "Europe/Lisbon", "Asia/Tokyo"} {
		got, err := svc.UpdateTimezone(context.Background(), uuid.New(), tz)
		if err != nil || got != tz || repo.updatedTZ != tz {
			t.Fatalf("tz=%q got=%q updated=%q err=%v", tz, got, repo.updatedTZ, err)
		}
	}
	if _, err := svc.UpdateTimezone(context.Background(), uuid.New(), "Local"); err == nil {
		t.Fatal("esperava rejeição para Local")
	}
}

func TestService_ParticipantLeftComPeekAllFalhandoRetornaErroSemFecharNemLimpar(t *testing.T) {
	repo := &fakeRepository{}
	inner := newMemoryActiveStateStore()
	store := &failingStateStore{memoryActiveStateStore: inner, peekErr: errors.New("valkey leitura falhou")}
	svc := NewService(repo, store)
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if _, err := inner.StartState(context.Background(), "PA_1", FieldCameraStartedAt, start); err != nil {
		t.Fatal(err)
	}
	buf := captureTrackingLog(t)

	err := svc.RecordParticipantLeft(context.Background(), ParticipantLeftInput{
		ParticipantSID: "PA_1",
		At:             start.Add(time.Minute),
		CloseSource:    CloseSourceWebhook,
	})

	if err == nil {
		t.Fatal("esperava erro do PeekAll")
	}
	if len(repo.closed) != 0 {
		t.Fatalf("participação fechada apesar da falha: %+v", repo.closed)
	}
	snap, peekErr := inner.PeekAll(context.Background(), "PA_1")
	if peekErr != nil || snap.CameraStartedAt == nil {
		t.Fatalf("estado KV deveria continuar intacto: snap=%+v err=%v", snap, peekErr)
	}
	if !strings.Contains(buf.String(), "step=peek_state") || !strings.Contains(buf.String(), "valkey leitura falhou") {
		t.Fatalf("log = %q, want step=peek_state com o erro", buf.String())
	}
}

func TestService_ParticipantLeftComClearAllFalhandoRetornaErro(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	repo := &fakeRepository{closeRes: CloseParticipationResult{Closed: true, UserID: uuid.New(), JoinedAt: at, LeftAt: at.Add(time.Minute)}}
	store := &failingStateStore{memoryActiveStateStore: newMemoryActiveStateStore(), clearErr: errors.New("valkey clear falhou")}
	svc := NewService(repo, store)
	buf := captureTrackingLog(t)

	err := svc.RecordParticipantLeft(context.Background(), ParticipantLeftInput{
		ParticipantSID: "PA_2",
		At:             at.Add(time.Minute),
		CloseSource:    CloseSourceWebhook,
	})

	if err == nil {
		t.Fatal("esperava erro do ClearAll")
	}
	if len(repo.closed) != 1 {
		t.Fatalf("participação deveria ter sido fechada antes do ClearAll: %+v", repo.closed)
	}
	if !strings.Contains(buf.String(), "step=clear_state") || !strings.Contains(buf.String(), "valkey clear falhou") {
		t.Fatalf("log = %q, want step=clear_state com o erro", buf.String())
	}
}

func TestService_TrackStateComAccumulateDurationsFalhandoRetornaErro(t *testing.T) {
	accumErr := errors.New("db accumulate falhou")
	repo := &fakeRepository{}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	userID, roomID := uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_1",
		RoomID:         roomID,
		UserID:         userID,
		Kind:           TrackKindCamera,
		Active:         true,
		At:             start,
	}); err != nil {
		t.Fatalf("start erro: %v", err)
	}
	repo.accumulateErr = accumErr
	buf := captureTrackingLog(t)

	err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_1",
		RoomID:         roomID,
		UserID:         userID,
		Kind:           TrackKindCamera,
		Active:         false,
		At:             start.Add(30 * time.Second),
	})

	if !errors.Is(err, accumErr) {
		t.Fatalf("err = %v, want %v", err, accumErr)
	}
	if len(repo.activities) != 1 || repo.activities[0].Metric != MetricCameraStarted {
		t.Fatalf("activities = %+v, want apenas camera_started sem segundos", repo.activities)
	}
	if !strings.Contains(buf.String(), "step=accumulate_durations") || !strings.Contains(buf.String(), "accumulate falhou") {
		t.Fatalf("log = %q, want step=accumulate_durations com o erro", buf.String())
	}
}

func TestService_AwayEndedComAccumulateDurationsFalhandoRetornaErro(t *testing.T) {
	accumErr := errors.New("db accumulate away falhou")
	repo := &fakeRepository{}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	userID, roomID := uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if err := svc.RecordAwayEntered(context.Background(), AwayEnteredInput{
		RoomID:         roomID,
		UserID:         userID,
		ParticipantSID: "PA_away",
		At:             start,
	}); err != nil {
		t.Fatalf("away entrou erro: %v", err)
	}
	repo.accumulateErr = accumErr
	buf := captureTrackingLog(t)

	err := svc.RecordAwayEnded(context.Background(), AwayEndedInput{
		RoomID: roomID,
		UserID: userID,
		At:     start.Add(45 * time.Second),
	})

	if !errors.Is(err, accumErr) {
		t.Fatalf("err = %v, want %v", err, accumErr)
	}
	if len(repo.activities) != 1 || repo.activities[0].Metric != MetricAwayEntered {
		t.Fatalf("activities = %+v, want apenas away_entered sem away_seconds", repo.activities)
	}
	if !strings.Contains(buf.String(), "step=accumulate_durations") || !strings.Contains(buf.String(), "metric=away_seconds") {
		t.Fatalf("log = %q, want step=accumulate_durations com metric=away_seconds", buf.String())
	}
}

func TestService_RoomFinishedComFalhaEmParticipanteNaoFechaSala(t *testing.T) {
	participantErr := errors.New("falha ao fechar PA_1")
	repo := &fakeRepository{
		openSIDsByRoomSID: map[string][]string{"RM_1": {"PA_1", "PA_2"}},
		closeErrBySID:     map[string]error{"PA_1": participantErr},
		closeRes:          CloseParticipationResult{Closed: true, UserID: uuid.New()},
	}
	svc := NewService(repo, newMemoryActiveStateStore())
	buf := captureTrackingLog(t)

	err := svc.RecordRoomFinished(context.Background(), RoomFinishedInput{
		RoomSID: "RM_1",
		RoomID:  uuid.New(),
		At:      time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
	})

	if !errors.Is(err, participantErr) {
		t.Fatalf("err = %v, want %v", err, participantErr)
	}
	if len(repo.closedRooms) != 0 {
		t.Fatalf("sala fechada apesar da falha de participante: %+v", repo.closedRooms)
	}
	if len(repo.closed) != 1 || repo.closed[0].LiveKitParticipantSID != "PA_2" {
		t.Fatalf("closed = %+v, want apenas PA_2", repo.closed)
	}
	if !strings.Contains(buf.String(), "step=close_participant_room_finished") || !strings.Contains(buf.String(), "sid=PA_1") {
		t.Fatalf("log = %q, want step=close_participant_room_finished para PA_1", buf.String())
	}
}

func TestService_RoomFinishedComFalhaAoFecharSalaRetornaErro(t *testing.T) {
	roomErr := errors.New("falha close room")
	repo := &fakeRepository{closeRoomErr: roomErr}
	svc := NewService(repo, newMemoryActiveStateStore())
	buf := captureTrackingLog(t)

	err := svc.RecordRoomFinished(context.Background(), RoomFinishedInput{
		RoomSID: "RM_2",
		At:      time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
	})

	if !errors.Is(err, roomErr) {
		t.Fatalf("err = %v, want %v", err, roomErr)
	}
	if !strings.Contains(buf.String(), "step=close_room_session") {
		t.Fatalf("log = %q, want step=close_room_session", buf.String())
	}
}

func TestService_RoomGoneComFalhaEmParticipanteNaoFechaSala(t *testing.T) {
	participantErr := errors.New("falha ao fechar PA_gone")
	repo := &fakeRepository{
		openSIDsByRoomSID: map[string][]string{"RM_gone": {"PA_gone"}},
		closeErrBySID:     map[string]error{"PA_gone": participantErr},
	}
	svc := NewService(repo, newMemoryActiveStateStore())
	buf := captureTrackingLog(t)

	err := svc.RecordRoomGone(context.Background(), RoomGoneInput{
		RoomSID: "RM_gone",
		RoomID:  uuid.New(),
		At:      time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
	})

	if !errors.Is(err, participantErr) {
		t.Fatalf("err = %v, want %v", err, participantErr)
	}
	if len(repo.closedRooms) != 0 {
		t.Fatalf("sala fechada apesar da falha de participante: %+v", repo.closedRooms)
	}
	if !strings.Contains(buf.String(), "step=close_participant_room_gone") || !strings.Contains(buf.String(), "sid=PA_gone") {
		t.Fatalf("log = %q, want step=close_participant_room_gone para PA_gone", buf.String())
	}
}

func TestService_RoomGonePorRoomIDFechaParticipacoesESessoes(t *testing.T) {
	roomID := uuid.New()
	repo := &fakeRepository{
		openSIDsByRoomID: map[uuid.UUID][]string{roomID: {"PA_room"}},
		closeRes:         CloseParticipationResult{Closed: true, UserID: uuid.New()},
	}
	svc := NewService(repo, newMemoryActiveStateStore())
	buf := captureTrackingLog(t)

	err := svc.RecordRoomGone(context.Background(), RoomGoneInput{
		RoomID: roomID,
		At:     time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
	})

	if err != nil {
		t.Fatalf("erro: %v", err)
	}
	if len(repo.closed) != 1 || repo.closed[0].LiveKitParticipantSID != "PA_room" {
		t.Fatalf("closed = %+v, want PA_room", repo.closed)
	}
	if len(repo.closedRoomsByID) != 1 || repo.closedRoomsByID[0] != roomID {
		t.Fatalf("closedRoomsByID = %+v, want %s", repo.closedRoomsByID, roomID)
	}
	if !strings.Contains(buf.String(), "tracking.gap_closed") {
		t.Fatalf("log = %q, want tracking.gap_closed", buf.String())
	}
}

func TestService_RoomGoneComFalhaAoFecharSalaRetornaErro(t *testing.T) {
	roomErr := errors.New("falha close room gone")
	repo := &fakeRepository{closeRoomErr: roomErr}
	svc := NewService(repo, newMemoryActiveStateStore())
	buf := captureTrackingLog(t)

	err := svc.RecordRoomGone(context.Background(), RoomGoneInput{
		RoomSID: "RM_gone2",
		At:      time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
	})

	if !errors.Is(err, roomErr) {
		t.Fatalf("err = %v, want %v", err, roomErr)
	}
	if len(repo.closedRooms) != 0 {
		t.Fatalf("sala fechada apesar do erro: %+v", repo.closedRooms)
	}
	if !strings.Contains(buf.String(), "step=close_room_gone") {
		t.Fatalf("log = %q, want step=close_room_gone", buf.String())
	}
}

func TestService_ReconcileRoomPropagaFalhasDeJoinEDeLeave(t *testing.T) {
	joinErr := errors.New("falha join PA_new")
	leaveErr := errors.New("falha leave PA_old")
	repo := &fakeRepository{
		upsertErr:         joinErr,
		openSIDsByRoomSID: map[string][]string{"RM_rec": {"PA_old"}},
		closeErrBySID:     map[string]error{"PA_old": leaveErr},
	}
	svc := NewService(repo, newMemoryActiveStateStore())
	buf := captureTrackingLog(t)
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	closed, err := svc.ReconcileRoom(context.Background(), ReconcileRoomInput{
		RoomSID:       "RM_rec",
		RoomID:        uuid.New(),
		RoomCreatedAt: at,
		Participants:  []ActiveParticipant{{SID: "PA_new", UserID: uuid.New()}},
		At:            at,
	})

	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	if !errors.Is(err, joinErr) || !errors.Is(err, leaveErr) {
		t.Fatalf("err = %v, want join e leave", err)
	}
	if !strings.Contains(buf.String(), "step=reconcile_join") || !strings.Contains(buf.String(), "step=reconcile_leave") {
		t.Fatalf("log = %q, want steps reconcile_join e reconcile_leave", buf.String())
	}
}

func TestService_ReconcileRoomPropagaFalhaDeListagem(t *testing.T) {
	listErr := errors.New("falha list open")
	joinErr := errors.New("falha join")
	repo := &fakeRepository{listByRoomSIDErr: listErr, upsertErr: joinErr}
	svc := NewService(repo, newMemoryActiveStateStore())
	buf := captureTrackingLog(t)
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	closed, err := svc.ReconcileRoom(context.Background(), ReconcileRoomInput{
		RoomSID:      "RM_rec2",
		RoomID:       uuid.New(),
		Participants: []ActiveParticipant{{SID: "PA_new", UserID: uuid.New()}},
		At:           at,
	})

	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	if !errors.Is(err, listErr) || !errors.Is(err, joinErr) {
		t.Fatalf("err = %v, want erro de listagem junto com o de join", err)
	}
	if !strings.Contains(buf.String(), "step=reconcile_list_open") {
		t.Fatalf("log = %q, want step=reconcile_list_open", buf.String())
	}
}
