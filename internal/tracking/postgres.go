package tracking

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var sentinelUUID = uuid.Nil

type PgRepository struct {
	pool    *pgxpool.Pool
	queries *Queries
}

var _ Repository = (*PgRepository)(nil)

func NewPgRepository(pool *pgxpool.Pool) *PgRepository {
	return &PgRepository{pool: pool, queries: New(pool)}
}

func (r *PgRepository) UpsertRoomAndParticipation(ctx context.Context, room RoomSessionUpsert, part ParticipationInsert) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := r.queries.WithTx(tx)
	if err := q.UpsertVoiceRoomSession(ctx, UpsertVoiceRoomSessionParams{
		LivekitRoomSid:   room.LiveKitRoomSID,
		RoomID:           nullableUUID(room.RoomID),
		DmConversationID: nullableUUID(room.DMConversationID),
		StartedAt:        room.StartedAt.UTC(),
		PeakParticipants: room.PeakParticipants,
	}); err != nil {
		return err
	}
	if err := q.InsertVoiceParticipation(ctx, InsertVoiceParticipationParams{
		LivekitParticipantSid: part.LiveKitParticipantSID,
		LivekitRoomSid:        pgtype.Text{String: part.LiveKitRoomSID, Valid: part.LiveKitRoomSID != ""},
		RoomID:                nullableUUID(part.RoomID),
		DmConversationID:      nullableUUID(part.DMConversationID),
		UserID:                part.UserID,
		JoinedAt:              part.JoinedAt.UTC(),
		ClientPlatform:        part.ClientPlatform,
		OpenSource:            part.OpenSource,
	}); err != nil {
		return err
	}
	if err := q.RefreshVoiceRoomPeak(ctx, RefreshVoiceRoomPeakParams{
		ObservedPeak:   room.PeakParticipants,
		LivekitRoomSid: pgtype.Text{String: part.LiveKitRoomSID, Valid: true},
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PgRepository) CloseParticipationAndRecordCopresence(ctx context.Context, params CloseParticipationParams) (CloseParticipationResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return CloseParticipationResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := r.queries.WithTx(tx)
	if _, err := q.LockVoiceRoomSessionByParticipant(ctx, params.LiveKitParticipantSID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return CloseParticipationResult{}, err
	}

	leftAt := params.LeftAt.UTC()
	row, err := q.CloseVoiceParticipation(ctx, CloseVoiceParticipationParams{
		LeftAt:                leftAt,
		AwaySeconds:           params.Durations.AwaySeconds,
		ScreenShareSeconds:    params.Durations.ScreenShareSeconds,
		CameraSeconds:         params.Durations.CameraSeconds,
		MutedSeconds:          0,
		CloseSource:           pgtype.Text{String: params.CloseSource, Valid: true},
		LivekitParticipantSid: params.LiveKitParticipantSID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CloseParticipationResult{}, nil
		}
		return CloseParticipationResult{}, err
	}

	effectiveLeftAt := leftAt
	if row.LeftAt.Valid {
		effectiveLeftAt = row.LeftAt.Time.UTC()
	}
	if err := recordCopresence(ctx, q, row, effectiveLeftAt); err != nil {
		return CloseParticipationResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CloseParticipationResult{}, err
	}
	return CloseParticipationResult{
		Closed:        true,
		LiveKitRoomID: row.LivekitRoomSid.String,
		UserID:        row.UserID,
		JoinedAt:      row.JoinedAt,
		LeftAt:        effectiveLeftAt,
	}, nil
}

func recordCopresence(ctx context.Context, q *Queries, departing CloseVoiceParticipationRow, leftAt time.Time) error {
	if !departing.LivekitRoomSid.Valid {
		return nil
	}
	peers, err := q.ListOpenPeerParticipations(ctx, ListOpenPeerParticipationsParams{
		LivekitRoomSid: departing.LivekitRoomSid,
		UserID:         departing.UserID,
		WindowEnd:      leftAt,
	})
	if err != nil {
		return err
	}
	for _, peer := range peers {
		a, b, ok := CanonicalPair(departing.UserID, peer.UserID)
		if !ok {
			continue
		}
		overlapStart := maxTime(departing.JoinedAt, peer.JoinedAt)
		for _, part := range SplitByUTCDay(overlapStart, leftAt) {
			if err := q.UpsertVoiceCopresenceDaily(ctx, UpsertVoiceCopresenceDailyParams{
				DayUtc:         part.DayUTC,
				UserAID:        a,
				UserBID:        b,
				OverlapSeconds: part.Seconds,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *PgRepository) AccumulateDurations(ctx context.Context, update DurationUpdate) (bool, error) {
	rows, err := r.queries.AccumulateParticipantDurations(ctx, AccumulateParticipantDurationsParams{
		AwaySeconds:           update.Durations.AwaySeconds,
		ScreenShareSeconds:    update.Durations.ScreenShareSeconds,
		CameraSeconds:         update.Durations.CameraSeconds,
		LivekitParticipantSid: update.LiveKitParticipantSID,
	})
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

func (r *PgRepository) ListOpenParticipationSIDsByRoomSID(ctx context.Context, roomSID string) ([]string, error) {
	return r.queries.ListOpenParticipationSIDsByRoomSID(ctx, pgtype.Text{String: roomSID, Valid: roomSID != ""})
}

func (r *PgRepository) ListOpenParticipationSIDsByRoomID(ctx context.Context, roomID uuid.UUID) ([]string, error) {
	return r.queries.ListOpenParticipationSIDsByRoomID(ctx, pgtype.UUID{Bytes: roomID, Valid: roomID != uuid.Nil})
}

func (r *PgRepository) CloseRoomSession(ctx context.Context, roomSID string, endedAt time.Time, reason string) error {
	return r.queries.CloseVoiceRoomSession(ctx, CloseVoiceRoomSessionParams{
		EndedAt:        endedAt.UTC(),
		CloseReason:    pgtype.Text{String: reason, Valid: reason != ""},
		LivekitRoomSid: roomSID,
	})
}

func (r *PgRepository) CloseOpenRoomSessionsByRoomID(ctx context.Context, roomID uuid.UUID, endedAt time.Time, reason string) error {
	return r.queries.CloseOpenVoiceRoomSessionsByRoomID(ctx, CloseOpenVoiceRoomSessionsByRoomIDParams{
		EndedAt:     endedAt.UTC(),
		CloseReason: pgtype.Text{String: reason, Valid: reason != ""},
		RoomID:      pgtype.UUID{Bytes: roomID, Valid: roomID != uuid.Nil},
	})
}

func (r *PgRepository) UpsertActivityAdd(ctx context.Context, delta ActivityDelta) error {
	return r.queries.UpsertActivityDailyAdd(ctx, UpsertActivityDailyAddParams{
		DayUtc:   delta.DayUTC.UTC(),
		UserID:   delta.UserID,
		ServerID: sentinelUUID,
		RoomID:   delta.RoomID,
		Metric:   delta.Metric,
		Value:    delta.Value,
	})
}

func (r *PgRepository) UpsertActivityAppOpen(ctx context.Context, dayUTC time.Time, userID uuid.UUID, metric string) error {
	return r.queries.UpsertActivityDailyAppOpen(ctx, UpsertActivityDailyAppOpenParams{
		DayUtc:   dayUTC.UTC(),
		UserID:   userID,
		ServerID: sentinelUUID,
		RoomID:   sentinelUUID,
		Metric:   metric,
	})
}

func (r *PgRepository) UpdateUserTimezone(ctx context.Context, userID uuid.UUID, tz string) error {
	return r.queries.UpdateUserTimezone(ctx, UpdateUserTimezoneParams{
		Timezone: tz,
		ID:       userID,
	})
}

func nullableUUID(id *uuid.UUID) pgtype.UUID {
	if id == nil || *id == uuid.Nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
