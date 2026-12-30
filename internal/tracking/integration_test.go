package tracking

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func newTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newTestValkey(t *testing.T) *redis.Client {
	t.Helper()
	kvURL := os.Getenv("KV_TEST_URL")
	if kvURL == "" {
		t.Skip("KV_TEST_URL não definido")
	}
	opt, err := redis.ParseURL(kvURL)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opt)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func seedUser(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := pool.Exec(context.Background(), `INSERT INTO users (id, username, password_hash, email) VALUES ($1, $2, 'x', $3)`, id, id.String(), id.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func seedRoom(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := pool.Exec(context.Background(), `INSERT INTO rooms (id, name, has_voice) VALUES ($1, $2, true)`, id, "room-"+id.String()[:8])
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestIntegration_DuplicateJoinLeftAndCopresenceMidnightSplit(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	repo := NewPgRepository(pool)
	store := NewKVActiveStateStore(kv, "test-"+uuid.NewString())
	svc := NewService(repo, store)

	roomID := seedRoom(t, pool)
	userA := seedUser(t, pool)
	userB := seedUser(t, pool)
	roomSID := "RM_" + uuid.NewString()
	partA := "PA_" + uuid.NewString()
	partB := "PA_" + uuid.NewString()
	joinAt := time.Date(2026, 12, 31, 23, 50, 0, 0, time.UTC)
	leaveAt := time.Date(2027, 1, 1, 0, 20, 0, 0, time.UTC)

	joinInA := ParticipantJoinedInput{RoomSID: roomSID, RoomID: roomID, ParticipantSID: partA, UserID: userA, At: joinAt, RoomCreatedAt: joinAt, PeakParticipants: 1, OpenSource: OpenSourceWebhook}
	joinInB := ParticipantJoinedInput{RoomSID: roomSID, RoomID: roomID, ParticipantSID: partB, UserID: userB, At: joinAt, RoomCreatedAt: joinAt, PeakParticipants: 2, OpenSource: OpenSourceWebhook}

	if err := svc.RecordParticipantJoined(ctx, joinInA); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordParticipantJoined(ctx, joinInA); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordParticipantJoined(ctx, joinInB); err != nil {
		t.Fatal(err)
	}

	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM voice_participation_sessions WHERE livekit_room_sid = $1`, roomSID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("participations = %d, want 2", count)
	}

	leaveInA := ParticipantLeftInput{RoomSID: roomSID, RoomID: roomID, ParticipantSID: partA, At: leaveAt, CloseSource: CloseSourceWebhook}
	if err := svc.RecordParticipantLeft(ctx, leaveInA); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordParticipantLeft(ctx, leaveInA); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordParticipantLeft(ctx, ParticipantLeftInput{RoomSID: roomSID, RoomID: roomID, ParticipantSID: partB, At: leaveAt.Add(5 * time.Minute), CloseSource: CloseSourceWebhook}); err != nil {
		t.Fatal(err)
	}

	aID, bID, _ := CanonicalPair(userA, userB)
	var day1, day2 int32
	if err := pool.QueryRow(ctx, `SELECT overlap_seconds FROM voice_copresence_daily WHERE day_utc = '2026-12-31' AND user_a_id = $1 AND user_b_id = $2`, aID, bID).Scan(&day1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT overlap_seconds FROM voice_copresence_daily WHERE day_utc = '2027-01-01' AND user_a_id = $1 AND user_b_id = $2`, aID, bID).Scan(&day2); err != nil {
		t.Fatal(err)
	}
	if day1 != 600 || day2 != 1200 {
		t.Fatalf("overlap day1=%d day2=%d, want 600 and 1200", day1, day2)
	}
}

func TestIntegration_ConcurrentJoinsPreserveMaxPeakAndLeavesNoDoubleCount(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	repo := NewPgRepository(pool)
	store := NewKVActiveStateStore(kv, "test-"+uuid.NewString())
	svc := NewService(repo, store)

	roomID := seedRoom(t, pool)
	roomSID := "RM_" + uuid.NewString()
	const n = 5
	users := make([]uuid.UUID, n)
	sids := make([]string, n)
	for i := range n {
		users[i] = seedUser(t, pool)
		sids[i] = "PA_" + uuid.NewString()
	}
	joinAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := svc.RecordParticipantJoined(ctx, ParticipantJoinedInput{
				RoomSID:          roomSID,
				RoomID:           roomID,
				ParticipantSID:   sids[idx],
				UserID:           users[idx],
				At:               joinAt,
				RoomCreatedAt:    joinAt,
				PeakParticipants: 1,
				OpenSource:       OpenSourceWebhook,
			}); err != nil {
				t.Errorf("join %d err: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	var peak int32
	if err := pool.QueryRow(ctx, `SELECT peak_participants FROM voice_room_sessions WHERE livekit_room_sid = $1`, roomSID).Scan(&peak); err != nil {
		t.Fatal(err)
	}
	if peak != n {
		t.Fatalf("peak_participants = %d, want %d", peak, n)
	}

	leaveAt := joinAt.Add(10 * time.Minute)
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := svc.RecordParticipantLeft(ctx, ParticipantLeftInput{
				RoomSID:        roomSID,
				RoomID:         roomID,
				ParticipantSID: sids[idx],
				At:             leaveAt,
				CloseSource:    CloseSourceWebhook,
			}); err != nil {
				t.Errorf("leave %d err: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	aID, bID, _ := CanonicalPair(users[0], users[1])
	var overlap int32
	if err := pool.QueryRow(ctx, `SELECT overlap_seconds FROM voice_copresence_daily WHERE day_utc = '2026-12-29' AND user_a_id = $1 AND user_b_id = $2`, aID, bID).Scan(&overlap); err != nil {
		t.Fatal(err)
	}
	if overlap != 600 {
		t.Fatalf("overlap = %d, want 600 (sem contagem dupla em saídas concorrentes)", overlap)
	}
}

func TestIntegration_DMConversationIDSucceedsAndBothSetFailsCheck(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	userID := seedUser(t, pool)
	roomID := seedRoom(t, pool)
	dmID := uuid.New()
	roomSID := "RM_" + uuid.NewString()
	now := time.Now().UTC()

	repo := NewPgRepository(pool)
	if err := repo.UpsertRoomAndParticipation(ctx,
		RoomSessionUpsert{LiveKitRoomSID: roomSID, DMConversationID: &dmID, StartedAt: now, PeakParticipants: 1},
		ParticipationInsert{LiveKitParticipantSID: "PA_" + uuid.NewString(), LiveKitRoomSID: roomSID, DMConversationID: &dmID, UserID: userID, JoinedAt: now, ClientPlatform: PlatformUnknown, OpenSource: OpenSourceWebhook},
	); err != nil {
		t.Fatalf("dm_conversation_id não deveria falhar FK: %v", err)
	}

	_, err := pool.Exec(ctx, `INSERT INTO voice_room_sessions (livekit_room_sid, room_id, dm_conversation_id, started_at) VALUES ($1, $2, $3, $4)`, "RM_"+uuid.NewString(), roomID, dmID, now)
	if err == nil {
		t.Fatal("esperava falha de CHECK quando room_id e dm_conversation_id estão ambos preenchidos")
	}
}

func TestIntegration_HydrateReconcilesMissingWebhookAndClosesDangling(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	repo := NewPgRepository(pool)
	store := NewKVActiveStateStore(kv, "test-"+uuid.NewString())
	svc := NewService(repo, store)

	roomID := seedRoom(t, pool)
	userA := seedUser(t, pool)
	userB := seedUser(t, pool)
	roomSID := "RM_" + uuid.NewString()
	partA := "PA_" + uuid.NewString()
	partB := "PA_" + uuid.NewString()
	t0 := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)

	if err := svc.RecordParticipantJoined(ctx, ParticipantJoinedInput{RoomSID: roomSID, RoomID: roomID, ParticipantSID: partA, UserID: userA, At: t0, RoomCreatedAt: t0, PeakParticipants: 1, OpenSource: OpenSourceWebhook}); err != nil {
		t.Fatal(err)
	}

	closed, err := svc.ReconcileRoom(ctx, ReconcileRoomInput{
		RoomSID:       roomSID,
		RoomID:        roomID,
		RoomCreatedAt: t0,
		Participants:  []ActiveParticipant{{SID: partB, UserID: userB}},
		At:            t0.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}

	var closeSource string
	if err := pool.QueryRow(ctx, `SELECT close_source FROM voice_participation_sessions WHERE livekit_participant_sid = $1`, partA).Scan(&closeSource); err != nil {
		t.Fatal(err)
	}
	if closeSource != CloseSourceHydrate {
		t.Fatalf("close_source = %q, want %q", closeSource, CloseSourceHydrate)
	}

	var openSource string
	if err := pool.QueryRow(ctx, `SELECT open_source FROM voice_participation_sessions WHERE livekit_participant_sid = $1`, partB).Scan(&openSource); err != nil {
		t.Fatal(err)
	}
	if openSource != OpenSourceHydrate {
		t.Fatalf("open_source = %q, want %q", openSource, OpenSourceHydrate)
	}
}

func TestIntegration_ValkeyActiveStateSurvivesNewStoreInstance(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	prefix := "test-" + uuid.NewString()
	store1 := NewKVActiveStateStore(kv, prefix)
	store2 := NewKVActiveStateStore(kv, prefix)
	repo := NewPgRepository(pool)
	svc1 := NewService(repo, store1)
	svc2 := NewService(repo, store2)

	roomID := seedRoom(t, pool)
	userID := seedUser(t, pool)
	roomSID := "RM_" + uuid.NewString()
	partSID := "PA_" + uuid.NewString()
	t0 := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)

	if err := svc1.RecordParticipantJoined(ctx, ParticipantJoinedInput{RoomSID: roomSID, RoomID: roomID, ParticipantSID: partSID, UserID: userID, At: t0, RoomCreatedAt: t0, PeakParticipants: 1, OpenSource: OpenSourceWebhook}); err != nil {
		t.Fatal(err)
	}
	if err := svc1.RecordTrackState(ctx, TrackStateInput{ParticipantSID: partSID, RoomID: roomID, UserID: userID, Kind: TrackKindCamera, Active: true, At: t0}); err != nil {
		t.Fatal(err)
	}
	if err := svc1.RecordAwayEntered(ctx, AwayEnteredInput{RoomID: roomID, UserID: userID, ParticipantSID: partSID, At: t0}); err != nil {
		t.Fatal(err)
	}
	if err := svc2.RecordParticipantLeft(ctx, ParticipantLeftInput{RoomSID: roomSID, RoomID: roomID, ParticipantSID: partSID, At: t0.Add(3 * time.Minute), CloseSource: CloseSourceWebhook}); err != nil {
		t.Fatal(err)
	}

	var camSec, awaySec int32
	if err := pool.QueryRow(ctx, `SELECT camera_seconds, away_seconds FROM voice_participation_sessions WHERE livekit_participant_sid = $1`, partSID).Scan(&camSec, &awaySec); err != nil {
		t.Fatal(err)
	}
	if camSec != 180 || awaySec != 180 {
		t.Fatalf("camera_seconds=%d away_seconds=%d, want 180 and 180", camSec, awaySec)
	}
}

func TestIntegration_HandlersTimezoneAndAppOpenDedupe(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	userID := seedUser(t, pool)
	otherID := seedUser(t, pool)
	svc := NewService(NewPgRepository(pool), NewKVActiveStateStore(kv, "test-"+uuid.NewString()))

	mux := http.NewServeMux()
	authMW := httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
		return httpx.UserClaims{UserID: userID}, nil
	})
	RegisterHandlers(mux, HandlerDeps{Service: svc, AuthMW: authMW})

	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "tok"})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	for _, tz := range []string{"America/Sao_Paulo", "Europe/Lisbon", "Asia/Tokyo"} {
		w := do(http.MethodPatch, "/api/me/timezone", `{"timezone":"`+tz+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("tz=%s status=%d body=%s", tz, w.Code, w.Body.String())
		}
		var saved string
		if err := pool.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, userID).Scan(&saved); err != nil {
			t.Fatal(err)
		}
		if saved != tz {
			t.Fatalf("saved tz=%q, want %q", saved, tz)
		}
	}
	if w := do(http.MethodPatch, "/api/me/timezone", `{"timezone":"Invalid/Zone"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid tz status=%d, want 400", w.Code)
	}

	for range 3 {
		w := do(http.MethodPost, "/api/activity/app-open", `{"platform":"web","user_id":"`+otherID.String()+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("app-open status=%d body=%s", w.Code, w.Body.String())
		}
	}
	var resp AppOpenResponse
	w := do(http.MethodPost, "/api/activity/app-open", `{"platform":"pwa"}`)
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || !strings.HasPrefix(resp.Metric, "app_opened_") {
		t.Fatalf("unexpected response: %s (%v)", w.Body.String(), err)
	}

	var webVal, otherVal int64
	if err := pool.QueryRow(ctx, `SELECT value FROM activity_daily WHERE user_id = $1 AND metric = 'app_opened_web'`, userID).Scan(&webVal); err != nil {
		t.Fatal(err)
	}
	if webVal != 1 {
		t.Fatalf("app_opened_web value=%d, want 1 (GREATEST dedupe)", webVal)
	}
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_daily WHERE user_id = $1`, otherID).Scan(&otherVal)
	if otherVal != 0 {
		t.Fatalf("outro usuário recebeu %d linhas (deveria derivar apenas de claims.UserID)", otherVal)
	}
}

func TestIntegration_ParticipationSemRoomSessionFechaPorSID(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	svc := NewService(NewPgRepository(pool), NewKVActiveStateStore(kv, "test-"+uuid.NewString()))
	userID := seedUser(t, pool)
	roomID := seedRoom(t, pool)
	partSID := "PA_" + uuid.NewString()
	now := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)

	if _, err := pool.Exec(ctx, `INSERT INTO voice_participation_sessions (livekit_participant_sid, livekit_room_sid, room_id, user_id, joined_at, open_source) VALUES ($1, NULL, $2, $3, $4, 'webhook')`, partSID, roomID, userID, now); err != nil {
		t.Fatal(err)
	}

	if err := svc.RecordParticipantLeft(ctx, ParticipantLeftInput{RoomID: roomID, ParticipantSID: partSID, At: now.Add(2 * time.Minute), CloseSource: CloseSourceWebhook}); err != nil {
		t.Fatal(err)
	}

	var leftAt *time.Time
	var closeSource string
	if err := pool.QueryRow(ctx, `SELECT left_at, close_source FROM voice_participation_sessions WHERE livekit_participant_sid = $1`, partSID).Scan(&leftAt, &closeSource); err != nil {
		t.Fatal(err)
	}
	if leftAt == nil || closeSource != CloseSourceWebhook {
		t.Fatalf("left_at=%v close_source=%q, want fechado como webhook", leftAt, closeSource)
	}
	var copresence int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM voice_copresence_daily WHERE user_a_id = $1 OR user_b_id = $1`, userID).Scan(&copresence); err != nil {
		t.Fatal(err)
	}
	if copresence != 0 {
		t.Fatalf("copresence = %d, want 0 sem room SID", copresence)
	}
}

func TestIntegration_RoomGonePorRoomSIDFechaSalaEDMParticipacao(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	svc := NewService(NewPgRepository(pool), NewKVActiveStateStore(kv, "test-"+uuid.NewString()))
	userID := seedUser(t, pool)
	dmID := uuid.New()
	roomSID := "RM_" + uuid.NewString()
	partSID := "PA_" + uuid.NewString()
	now := time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)

	if err := svc.RecordParticipantJoined(ctx, ParticipantJoinedInput{
		RoomSID:          roomSID,
		DMConversationID: &dmID,
		ParticipantSID:   partSID,
		UserID:           userID,
		At:               now,
		RoomCreatedAt:    now,
		PeakParticipants: 1,
		OpenSource:       OpenSourceWebhook,
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.RecordRoomGone(ctx, RoomGoneInput{RoomSID: roomSID, At: now.Add(3 * time.Minute)}); err != nil {
		t.Fatal(err)
	}

	var leftAt *time.Time
	var closeSource string
	if err := pool.QueryRow(ctx, `SELECT left_at, close_source FROM voice_participation_sessions WHERE livekit_participant_sid = $1`, partSID).Scan(&leftAt, &closeSource); err != nil {
		t.Fatal(err)
	}
	if leftAt == nil || closeSource != CloseSourceRoomGone {
		t.Fatalf("left_at=%v close_source=%q, want room_gone", leftAt, closeSource)
	}
	var endedAt *time.Time
	var reason string
	if err := pool.QueryRow(ctx, `SELECT ended_at, close_reason FROM voice_room_sessions WHERE livekit_room_sid = $1`, roomSID).Scan(&endedAt, &reason); err != nil {
		t.Fatal(err)
	}
	if endedAt == nil || reason != CloseReasonRoomGone {
		t.Fatalf("ended_at=%v close_reason=%q, want room_gone", endedAt, reason)
	}
}

func TestIntegration_RoomGonePorRoomIDFechaParticipacaoESala(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	kv := newTestValkey(t)
	svc := NewService(NewPgRepository(pool), NewKVActiveStateStore(kv, "test-"+uuid.NewString()))
	userID := seedUser(t, pool)
	roomID := seedRoom(t, pool)
	roomSID := "RM_" + uuid.NewString()
	partSID := "PA_" + uuid.NewString()
	now := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)

	if err := svc.RecordParticipantJoined(ctx, ParticipantJoinedInput{
		RoomSID:          roomSID,
		RoomID:           roomID,
		ParticipantSID:   partSID,
		UserID:           userID,
		At:               now,
		RoomCreatedAt:    now,
		PeakParticipants: 1,
		OpenSource:       OpenSourceWebhook,
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.RecordRoomGone(ctx, RoomGoneInput{RoomID: roomID, At: now.Add(3 * time.Minute)}); err != nil {
		t.Fatal(err)
	}

	var leftAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT left_at FROM voice_participation_sessions WHERE livekit_participant_sid = $1`, partSID).Scan(&leftAt); err != nil {
		t.Fatal(err)
	}
	if leftAt == nil {
		t.Fatal("participação ficou aberta após room_gone por room_id")
	}
	var endedAt *time.Time
	var reason string
	if err := pool.QueryRow(ctx, `SELECT ended_at, close_reason FROM voice_room_sessions WHERE livekit_room_sid = $1`, roomSID).Scan(&endedAt, &reason); err != nil {
		t.Fatal(err)
	}
	if endedAt == nil || reason != CloseReasonRoomGone {
		t.Fatalf("ended_at=%v close_reason=%q, want room_gone", endedAt, reason)
	}
}

func TestIntegration_RestoreAllSetsTTL(t *testing.T) {
	ctx := context.Background()
	kv := newTestValkey(t)
	store := NewKVActiveStateStore(kv, "test-"+uuid.NewString())
	startedAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	if err := store.RestoreAll(ctx, "PA_restore", ActiveStateSnapshot{CameraStartedAt: &startedAt}); err != nil {
		t.Fatal(err)
	}

	got, ok, err := store.PeekState(ctx, "PA_restore", FieldCameraStartedAt)
	if err != nil || !ok || !got.Equal(startedAt) {
		t.Fatalf("PeekState = (%v, %v, %v), want (%v, true, nil)", got, ok, err, startedAt)
	}
	ttl, err := kv.TTL(ctx, store.participantKey("PA_restore")).Result()
	if err != nil {
		t.Fatal(err)
	}
	if ttl <= 0 || ttl > activeStateTTL {
		t.Fatalf("TTL = %v, want (0, %v]", ttl, activeStateTTL)
	}
}

func TestIntegration_PopAndRestoreStateAndAwaySetTTLAndNoOverwrite(t *testing.T) {
	ctx := context.Background()
	kv := newTestValkey(t)
	store := NewKVActiveStateStore(kv, "test-"+uuid.NewString())
	userID := uuid.New()
	t1 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	if _, err := store.StartState(ctx, "PA_pop", FieldCameraStartedAt, t1); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.PopState(ctx, "PA_pop", FieldCameraStartedAt)
	if err != nil || !ok || !got.Equal(t1) {
		t.Fatalf("PopState = (%v, %v, %v), want (%v, true, nil)", got, ok, err, t1)
	}
	_, ok, err = store.PopState(ctx, "PA_pop", FieldCameraStartedAt)
	if err != nil || ok {
		t.Fatalf("second PopState = (_, %v, %v), want false, nil", ok, err)
	}

	if err := store.RestoreState(ctx, "PA_pop", FieldCameraStartedAt, t1); err != nil {
		t.Fatal(err)
	}
	ttl, err := kv.TTL(ctx, store.participantKey("PA_pop")).Result()
	if err != nil || ttl <= 0 || ttl > activeStateTTL {
		t.Fatalf("participant TTL = %v (err=%v), want (0, %v]", ttl, err, activeStateTTL)
	}
	if err := store.RestoreState(ctx, "PA_pop", FieldCameraStartedAt, t2); err != nil {
		t.Fatal(err)
	}
	got, ok, err = store.PeekState(ctx, "PA_pop", FieldCameraStartedAt)
	if err != nil || !ok || !got.Equal(t1) {
		t.Fatalf("RestoreState overwrote existing field: got (%v, %v, %v), want %v", got, ok, err, t1)
	}

	if err := store.RestoreAwayParticipant(ctx, userID, "PA_away_1"); err != nil {
		t.Fatal(err)
	}
	awayTTL, err := kv.TTL(ctx, store.awaySIDKey(userID)).Result()
	if err != nil || awayTTL <= 0 || awayTTL > activeStateTTL {
		t.Fatalf("away TTL = %v (err=%v), want (0, %v]", awayTTL, err, activeStateTTL)
	}
	if err := store.RestoreAwayParticipant(ctx, userID, "PA_away_2"); err != nil {
		t.Fatal(err)
	}
	sid, ok, err := store.PopAwayParticipant(ctx, userID)
	if err != nil || !ok || sid != "PA_away_1" {
		t.Fatalf("PopAwayParticipant = (%q, %v, %v), want (PA_away_1, true, nil)", sid, ok, err)
	}
	_, ok, err = store.PopAwayParticipant(ctx, userID)
	if err != nil || ok {
		t.Fatalf("second PopAwayParticipant = (_, %v, %v), want false, nil", ok, err)
	}
}
