package tracking

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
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

func (m *memoryActiveStateStore) PopState(_ context.Context, participantSID, field string) (time.Time, bool, error) {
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

func (m *memoryActiveStateStore) RestoreState(_ context.Context, participantSID, field string, startedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fields, ok := m.states[participantSID]
	if !ok {
		fields = make(map[string]time.Time)
		m.states[participantSID] = fields
	}
	if _, exists := fields[field]; !exists {
		fields[field] = startedAt.UTC()
	}
	return nil
}

func (m *memoryActiveStateStore) PopAll(_ context.Context, participantSID string) (ActiveStateSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fields := m.states[participantSID]
	delete(m.states, participantSID)
	return snapshotFromFields(fields), nil
}

func (m *memoryActiveStateStore) RestoreAll(_ context.Context, participantSID string, snap ActiveStateSnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fields, ok := m.states[participantSID]
	if !ok {
		fields = make(map[string]time.Time)
		m.states[participantSID] = fields
	}
	restoreField := func(name string, at *time.Time) {
		if at == nil {
			return
		}
		if _, exists := fields[name]; !exists {
			fields[name] = at.UTC()
		}
	}
	restoreField(FieldScreenShareStartedAt, snap.ScreenShareStartedAt)
	restoreField(FieldCameraStartedAt, snap.CameraStartedAt)
	restoreField(FieldAwayStartedAt, snap.AwayStartedAt)
	return nil
}

func (m *memoryActiveStateStore) peekAllSnapshot(participantSID string) ActiveStateSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return snapshotFromFields(m.states[participantSID])
}

func snapshotFromFields(fields map[string]time.Time) ActiveStateSnapshot {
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
	return snap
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

func (m *memoryActiveStateStore) RestoreAwayParticipant(_ context.Context, userID uuid.UUID, participantSID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.awaySID[userID]; !exists {
		m.awaySID[userID] = participantSID
	}
	return nil
}

func (m *memoryActiveStateStore) SwapAwayParticipant(_ context.Context, userID uuid.UUID, participantSID string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev, ok := m.awaySID[userID]
	m.awaySID[userID] = participantSID
	return prev, ok, nil
}

func (m *memoryActiveStateStore) DeleteAwayParticipantIfMatch(_ context.Context, userID uuid.UUID, expectedSID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sid, ok := m.awaySID[userID]
	if !ok || sid != expectedSID {
		return false, nil
	}
	delete(m.awaySID, userID)
	return true, nil
}

type failingStateStore struct {
	*memoryActiveStateStore
	popErr       error
	clearAwayErr error
}

func (f *failingStateStore) PopAll(ctx context.Context, participantSID string) (ActiveStateSnapshot, error) {
	if f.popErr != nil {
		return ActiveStateSnapshot{}, f.popErr
	}
	return f.memoryActiveStateStore.PopAll(ctx, participantSID)
}

func (f *failingStateStore) DeleteAwayParticipantIfMatch(ctx context.Context, userID uuid.UUID, expectedSID string) (bool, error) {
	if f.clearAwayErr != nil {
		return false, f.clearAwayErr
	}
	return f.memoryActiveStateStore.DeleteAwayParticipantIfMatch(ctx, userID, expectedSID)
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
	mu                sync.Mutex
	upsertErr         error
	closeErr          error
	closeErrBySID     map[string]error
	closeFn           func(ctx context.Context, params CloseParticipationParams) (CloseParticipationResult, error)
	accumulateErr     error
	accumulateFn      func(ctx context.Context, update DurationUpdate) (bool, error)
	accumulateZero    bool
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

func (f *fakeRepository) CloseParticipationAndRecordCopresence(ctx context.Context, params CloseParticipationParams) (CloseParticipationResult, error) {
	if f.closeFn != nil {
		return f.closeFn(ctx, params)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err, ok := f.closeErrBySID[params.LiveKitParticipantSID]; ok {
		return CloseParticipationResult{}, err
	}
	if f.closeErr != nil {
		return CloseParticipationResult{}, f.closeErr
	}
	f.closed = append(f.closed, params)
	return f.closeRes, nil
}

func (f *fakeRepository) AccumulateDurations(ctx context.Context, update DurationUpdate) (bool, error) {
	if f.accumulateFn != nil {
		return f.accumulateFn(ctx, update)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.accumulateErr != nil {
		return false, f.accumulateErr
	}
	if f.accumulateZero {
		return false, nil
	}
	f.accumulated = append(f.accumulated, update)
	return true, nil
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
	f.mu.Lock()
	defer f.mu.Unlock()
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
	snap := store.peekAllSnapshot("PA_1")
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

func TestService_ParticipantLeftComPopAllFalhandoRetornaErroSemFecharNemLimpar(t *testing.T) {
	repo := &fakeRepository{}
	inner := newMemoryActiveStateStore()
	store := &failingStateStore{memoryActiveStateStore: inner, popErr: errors.New("valkey leitura falhou")}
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
		t.Fatal("esperava erro do PopAll")
	}
	if len(repo.closed) != 0 {
		t.Fatalf("participação fechada apesar da falha: %+v", repo.closed)
	}
	snap := inner.peekAllSnapshot("PA_1")
	if snap.CameraStartedAt == nil {
		t.Fatalf("estado KV deveria continuar intacto: snap=%+v", snap)
	}
	if !strings.Contains(buf.String(), "step=pop_state") || !strings.Contains(buf.String(), "valkey leitura falhou") {
		t.Fatalf("log = %q, want step=pop_state com o erro", buf.String())
	}
}

func TestService_ParticipantLeftComClearAwayFalhandoRetornaErro(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	repo := &fakeRepository{closeRes: CloseParticipationResult{Closed: true, UserID: uuid.New(), JoinedAt: at, LeftAt: at.Add(time.Minute)}}
	store := &failingStateStore{memoryActiveStateStore: newMemoryActiveStateStore(), clearAwayErr: errors.New("valkey clear falhou")}
	svc := NewService(repo, store)
	buf := captureTrackingLog(t)

	err := svc.RecordParticipantLeft(context.Background(), ParticipantLeftInput{
		ParticipantSID: "PA_2",
		At:             at.Add(time.Minute),
		CloseSource:    CloseSourceWebhook,
	})

	if err == nil {
		t.Fatal("esperava erro ao limpar away_sid")
	}
	if len(repo.closed) != 1 {
		t.Fatalf("participação deveria ter sido fechada antes de limpar away_sid: %+v", repo.closed)
	}
	if !strings.Contains(buf.String(), "step=clear_away_sid") || !strings.Contains(buf.String(), "valkey clear falhou") {
		t.Fatalf("log = %q, want step=clear_away_sid com o erro", buf.String())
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
	snap := store.peekAllSnapshot("PA_1")
	if snap.CameraStartedAt == nil {
		t.Fatalf("estado camera_started_at foi apagado apesar da falha do DB: snap=%+v", snap)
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
	snap := store.peekAllSnapshot("PA_away")
	if snap.AwayStartedAt == nil {
		t.Fatalf("estado away_started_at foi apagado apesar da falha do DB: snap=%+v", snap)
	}
	if store.awaySID[userID] != "PA_away" {
		t.Fatalf("away_sid foi apagado apesar da falha do DB: got %q, want PA_away", store.awaySID[userID])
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

func TestHandlers_CacheControlPrivateNoStoreEmErros(t *testing.T) {
	svc := NewService(&fakeRepository{}, newMemoryActiveStateStore())
	mux := http.NewServeMux()
	authMW := httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
		return httpx.UserClaims{UserID: uuid.New()}, nil
	})
	RegisterHandlers(mux, HandlerDeps{Service: svc, AuthMW: authMW})

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "timezone invalid json", method: http.MethodPatch, path: "/api/me/timezone", body: "{"},
		{name: "timezone invalid zone", method: http.MethodPatch, path: "/api/me/timezone", body: `{"timezone":"Invalid/Zone"}`},
		{name: "app open invalid json", method: http.MethodPost, path: "/api/activity/app-open", body: "{"},
		{name: "app open invalid platform", method: http.MethodPost, path: "/api/activity/app-open", body: `{"platform":"mobile"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "tok"})
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code < 400 {
				t.Fatalf("status = %d, want 4xx", w.Code)
			}
			if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
				t.Fatalf("Cache-Control = %q, want private, no-store", got)
			}
		})
	}
}

func TestService_AccumulateZeroRowsNaoRegistraActivitySpan(t *testing.T) {
	repo := &fakeRepository{accumulateZero: true}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	userID, roomID := uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	if err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_cam", RoomID: roomID, UserID: userID, Kind: TrackKindCamera, Active: true, At: start,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_cam", RoomID: roomID, UserID: userID, Kind: TrackKindCamera, Active: false, At: start.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordAwayEntered(context.Background(), AwayEnteredInput{
		RoomID: roomID, UserID: userID, ParticipantSID: "PA_away", At: start,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordAwayEnded(context.Background(), AwayEndedInput{
		RoomID: roomID, UserID: userID, At: start.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	for _, act := range repo.activities {
		if act.Metric == MetricCameraSeconds || act.Metric == MetricAwaySeconds {
			t.Fatalf("registrou activity_daily indevida com 0 rows atualizadas: %+v", repo.activities)
		}
	}
	if store.peekAllSnapshot("PA_cam").CameraStartedAt != nil || store.peekAllSnapshot("PA_away").AwayStartedAt != nil {
		t.Fatalf("esperava limpeza condicional dos estados antigos após accumulate com 0 rows")
	}
}

func TestService_AwayEnteredAoTrocarSIDFechaAnterior(t *testing.T) {
	repo := &fakeRepository{}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	userID, oldRoom, newRoom := uuid.New(), uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	switchedAt := start.Add(2 * time.Minute)

	if err := svc.RecordAwayEntered(context.Background(), AwayEnteredInput{
		RoomID: oldRoom, UserID: userID, ParticipantSID: "PA_old", At: start,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordAwayEntered(context.Background(), AwayEnteredInput{
		RoomID: newRoom, PrevRoomID: oldRoom, UserID: userID, ParticipantSID: "PA_new", At: switchedAt,
	}); err != nil {
		t.Fatal(err)
	}

	if len(repo.accumulated) != 1 || repo.accumulated[0].LiveKitParticipantSID != "PA_old" || repo.accumulated[0].Durations.AwaySeconds != 120 {
		t.Fatalf("accumulated = %+v, want PA_old com 120s", repo.accumulated)
	}
	if store.peekAllSnapshot("PA_old").AwayStartedAt != nil {
		t.Fatal("esperava away_started_at de PA_old fechado")
	}
	if store.peekAllSnapshot("PA_new").AwayStartedAt == nil {
		t.Fatal("esperava away_started_at de PA_new aberto")
	}
	if store.awaySID[userID] != "PA_new" {
		t.Fatalf("awaySID = %q, want PA_new", store.awaySID[userID])
	}
	foundPrevRoom := false
	for _, act := range repo.activities {
		if act.Metric == MetricAwaySeconds && act.RoomID == oldRoom && act.Value == 120 {
			foundPrevRoom = true
		}
	}
	if !foundPrevRoom {
		t.Fatalf("esperava away_seconds=120 na sala anterior %s, got %+v", oldRoom, repo.activities)
	}
}

func TestService_ParticipantLeftLimpaAwaySIDCondicionalmente(t *testing.T) {
	userID := uuid.New()
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	repo := &fakeRepository{closeRes: CloseParticipationResult{Closed: true, UserID: userID, JoinedAt: at, LeftAt: at.Add(time.Minute)}}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	store.awaySID[userID] = "PA_new"

	if err := svc.RecordParticipantLeft(context.Background(), ParticipantLeftInput{
		ParticipantSID: "PA_old", At: at.Add(time.Minute), CloseSource: CloseSourceWebhook,
	}); err != nil {
		t.Fatal(err)
	}
	if store.awaySID[userID] != "PA_new" {
		t.Fatalf("awaySID = %q, não deveria apagar SID diferente", store.awaySID[userID])
	}

	if err := svc.RecordParticipantLeft(context.Background(), ParticipantLeftInput{
		ParticipantSID: "PA_new", At: at.Add(2 * time.Minute), CloseSource: CloseSourceWebhook,
	}); err != nil {
		t.Fatal(err)
	}
	if _, exists := store.awaySID[userID]; exists {
		t.Fatalf("esperava awaySID removido para PA_new, got %q", store.awaySID[userID])
	}
}

func TestService_RoomFinishedDaTimeoutIndividualPorParticipante(t *testing.T) {
	var deadlines []time.Time
	repo := &fakeRepository{
		openSIDsByRoomSID: map[string][]string{"RM_batch": {"PA_1", "PA_2"}},
		closeFn: func(ctx context.Context, params CloseParticipationParams) (CloseParticipationResult, error) {
			d, ok := ctx.Deadline()
			if !ok {
				t.Errorf("participante %s sem deadline", params.LiveKitParticipantSID)
			}
			deadlines = append(deadlines, d)
			time.Sleep(15 * time.Millisecond)
			return CloseParticipationResult{Closed: true, UserID: uuid.New()}, nil
		},
	}
	svc := NewService(repo, newMemoryActiveStateStore())

	if err := svc.RecordRoomFinished(context.Background(), RoomFinishedInput{
		RoomSID: "RM_batch", RoomID: uuid.New(), At: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	if len(deadlines) != 2 {
		t.Fatalf("deadlines = %d, want 2", len(deadlines))
	}
	if !deadlines[1].After(deadlines[0]) {
		t.Fatalf("deadlines[1]=%v deveria ser posterior a deadlines[0]=%v (timeout individual)", deadlines[1], deadlines[0])
	}
}

func TestService_TrackStateStopConcorrenteNaoDuplica(t *testing.T) {
	repo := &fakeRepository{}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	userID, roomID := uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_dup", RoomID: roomID, UserID: userID, Kind: TrackKindScreenShare, Active: true, At: start,
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calls int
	repo.accumulateFn = func(_ context.Context, update DurationUpdate) (bool, error) {
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		calls++
		repo.accumulated = append(repo.accumulated, update)
		mu.Unlock()
		return true, nil
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.RecordTrackState(context.Background(), TrackStateInput{
				ParticipantSID: "PA_dup", RoomID: roomID, UserID: userID, Kind: TrackKindScreenShare, Active: false, At: start.Add(time.Minute),
			}); err != nil {
				t.Errorf("stop err: %v", err)
			}
		}()
	}
	wg.Wait()

	if calls != 1 {
		t.Fatalf("AccumulateDurations chamadas = %d, want 1", calls)
	}
	secEvents := 0
	for _, act := range repo.activities {
		if act.Metric == MetricScreenShareSeconds {
			secEvents++
		}
	}
	if secEvents != 1 {
		t.Fatalf("screen_share_seconds eventos = %d, want 1 (%+v)", secEvents, repo.activities)
	}
}

func TestService_TrackStateStopVsLeaveNaoDuplica(t *testing.T) {
	userID, roomID := uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	repo := &fakeRepository{}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	if _, err := store.StartState(context.Background(), "PA_race", FieldScreenShareStartedAt, start); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var totalSeconds int32
	repo.accumulateFn = func(_ context.Context, update DurationUpdate) (bool, error) {
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		totalSeconds += update.Durations.ScreenShareSeconds
		mu.Unlock()
		return true, nil
	}
	repo.closeFn = func(_ context.Context, params CloseParticipationParams) (CloseParticipationResult, error) {
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		totalSeconds += params.Durations.ScreenShareSeconds
		mu.Unlock()
		return CloseParticipationResult{Closed: true, UserID: userID, JoinedAt: start, LeftAt: end}, nil
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := svc.RecordTrackState(context.Background(), TrackStateInput{
			ParticipantSID: "PA_race", RoomID: roomID, UserID: userID, Kind: TrackKindScreenShare, Active: false, At: end,
		}); err != nil {
			t.Errorf("stop err: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := svc.RecordParticipantLeft(context.Background(), ParticipantLeftInput{
			ParticipantSID: "PA_race", RoomID: roomID, At: end, CloseSource: CloseSourceWebhook,
		}); err != nil {
			t.Errorf("leave err: %v", err)
		}
	}()
	wg.Wait()

	if totalSeconds != 60 {
		t.Fatalf("total ScreenShareSeconds = %d, want 60 (sem dupla contagem stop vs leave)", totalSeconds)
	}
}

func TestService_AwayEndedConcorrenteNaoDuplica(t *testing.T) {
	userID, roomID := uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	repo := &fakeRepository{}
	store := newMemoryActiveStateStore()
	svc := NewService(repo, store)
	if err := svc.RecordAwayEntered(context.Background(), AwayEnteredInput{
		RoomID: roomID, UserID: userID, ParticipantSID: "PA_away_dup", At: start,
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calls int
	repo.accumulateFn = func(_ context.Context, update DurationUpdate) (bool, error) {
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		calls++
		repo.accumulated = append(repo.accumulated, update)
		mu.Unlock()
		return true, nil
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.RecordAwayEnded(context.Background(), AwayEndedInput{
				RoomID: roomID, UserID: userID, At: start.Add(time.Minute),
			}); err != nil {
				t.Errorf("away ended err: %v", err)
			}
		}()
	}
	wg.Wait()

	if calls != 1 {
		t.Fatalf("AccumulateDurations chamadas = %d, want 1", calls)
	}
	secEvents := 0
	for _, act := range repo.activities {
		if act.Metric == MetricAwaySeconds {
			secEvents++
		}
	}
	if secEvents != 1 {
		t.Fatalf("away_seconds eventos = %d, want 1 (%+v)", secEvents, repo.activities)
	}
}

func TestService_TrackStateRestoreNaoSobrescreveStartMaisNovo(t *testing.T) {
	userID, roomID := uuid.New(), uuid.New()
	oldStart := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	newStart := oldStart.Add(5 * time.Minute)
	store := newMemoryActiveStateStore()
	repo := &fakeRepository{}
	svc := NewService(repo, store)
	if _, err := store.StartState(context.Background(), "PA_new", FieldCameraStartedAt, oldStart); err != nil {
		t.Fatal(err)
	}
	repo.accumulateFn = func(_ context.Context, _ DurationUpdate) (bool, error) {
		_, _ = store.StartState(context.Background(), "PA_new", FieldCameraStartedAt, newStart)
		return false, errors.New("db falha")
	}

	err := svc.RecordTrackState(context.Background(), TrackStateInput{
		ParticipantSID: "PA_new", RoomID: roomID, UserID: userID, Kind: TrackKindCamera, Active: false, At: oldStart.Add(time.Minute),
	})
	if err == nil {
		t.Fatal("esperava erro do repositório")
	}
	got := store.peekAllSnapshot("PA_new").CameraStartedAt
	if got == nil || !got.Equal(newStart) {
		t.Fatalf("CameraStartedAt = %v, want %v (restore não deve sobrescrever start novo)", got, newStart)
	}
}

func TestService_BatchDetachedCtxTimeout60s(t *testing.T) {
	batchCtx, cancel := batchDetachedCtx(context.Background())
	defer cancel()
	deadline, ok := batchCtx.Deadline()
	if !ok {
		t.Fatal("batchDetachedCtx sem deadline")
	}
	remaining := time.Until(deadline)
	if remaining < 55*time.Second || remaining > 60*time.Second {
		t.Fatalf("batch deadline remaining = %v, want (55s, 60s]", remaining)
	}
}

func TestService_AwayEnteredRestoreNaoSobrescreveNovoSID(t *testing.T) {
	userID, oldRoom, newRoom := uuid.New(), uuid.New(), uuid.New()
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	store := newMemoryActiveStateStore()
	repo := &fakeRepository{}
	svc := NewService(repo, store)
	if err := svc.RecordAwayEntered(context.Background(), AwayEnteredInput{
		RoomID: oldRoom, UserID: userID, ParticipantSID: "PA_old", At: start,
	}); err != nil {
		t.Fatal(err)
	}
	repo.accumulateErr = errors.New("db falha")

	if err := svc.RecordAwayEntered(context.Background(), AwayEnteredInput{
		RoomID: newRoom, PrevRoomID: oldRoom, UserID: userID, ParticipantSID: "PA_new", At: start.Add(time.Minute),
	}); err != nil {
		t.Fatalf("RecordAwayEntered err = %v, want nil (warn logged)", err)
	}
	if store.awaySID[userID] != "PA_new" {
		t.Fatalf("awaySID = %q, want PA_new", store.awaySID[userID])
	}
	if store.peekAllSnapshot("PA_old").AwayStartedAt == nil {
		t.Fatal("PA_old away_started_at deveria ser restaurado em falha de DB")
	}
	if store.peekAllSnapshot("PA_new").AwayStartedAt == nil {
		t.Fatal("PA_new away_started_at deveria estar ativo")
	}
}
