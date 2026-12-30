package main

import (
	"context"

	"github.com/Luzin7/vozzera-backend/internal/tracking"
	"github.com/Luzin7/vozzera-backend/internal/voice"
)

type voiceTrackingAdapter struct {
	svc *tracking.Service
}

var _ voice.Tracker = (*voiceTrackingAdapter)(nil)

func (a *voiceTrackingAdapter) OnParticipantJoined(ctx context.Context, ev voice.TrackJoinedEvent) error {
	return a.svc.RecordParticipantJoined(ctx, tracking.ParticipantJoinedInput{
		RoomSID:          ev.RoomSID,
		RoomID:           ev.RoomID,
		ParticipantSID:   ev.ParticipantSID,
		UserID:           ev.UserID,
		At:               ev.At,
		RoomCreatedAt:    ev.RoomCreatedAt,
		PeakParticipants: ev.PeakParticipants,
		OpenSource:       tracking.OpenSourceWebhook,
	})
}

func (a *voiceTrackingAdapter) OnParticipantLeft(ctx context.Context, ev voice.TrackLeftEvent) error {
	return a.svc.RecordParticipantLeft(ctx, tracking.ParticipantLeftInput{
		RoomSID:        ev.RoomSID,
		RoomID:         ev.RoomID,
		ParticipantSID: ev.ParticipantSID,
		At:             ev.At,
		CloseSource:    tracking.CloseSourceWebhook,
	})
}

func (a *voiceTrackingAdapter) OnRoomFinished(ctx context.Context, ev voice.TrackFinishedEvent) error {
	return a.svc.RecordRoomFinished(ctx, tracking.RoomFinishedInput{
		RoomSID: ev.RoomSID,
		RoomID:  ev.RoomID,
		At:      ev.At,
	})
}

func (a *voiceTrackingAdapter) OnRoomGone(ctx context.Context, ev voice.TrackGoneEvent) error {
	return a.svc.RecordRoomGone(ctx, tracking.RoomGoneInput{
		RoomSID: ev.RoomSID,
		RoomID:  ev.RoomID,
		At:      ev.At,
	})
}

func (a *voiceTrackingAdapter) OnTrackState(ctx context.Context, ev voice.TrackMediaEvent) error {
	return a.svc.RecordTrackState(ctx, tracking.TrackStateInput{
		ParticipantSID: ev.ParticipantSID,
		RoomID:         ev.RoomID,
		UserID:         ev.UserID,
		Kind:           ev.Kind,
		Active:         ev.Active,
		At:             ev.At,
	})
}

func (a *voiceTrackingAdapter) OnAwayEntered(ctx context.Context, ev voice.TrackAwayEvent) error {
	return a.svc.RecordAwayEntered(ctx, tracking.AwayEnteredInput{
		RoomID:         ev.RoomID,
		PrevRoomID:     ev.PrevRoomID,
		UserID:         ev.UserID,
		ParticipantSID: ev.ParticipantSID,
		At:             ev.At,
	})
}

func (a *voiceTrackingAdapter) OnAwayEnded(ctx context.Context, ev voice.TrackAwayEndedEvent) error {
	return a.svc.RecordAwayEnded(ctx, tracking.AwayEndedInput{
		RoomID: ev.RoomID,
		UserID: ev.UserID,
		At:     ev.At,
	})
}

func (a *voiceTrackingAdapter) OnReconcileRoom(ctx context.Context, ev voice.TrackReconcileEvent) error {
	participants := make([]tracking.ActiveParticipant, len(ev.Participants))
	for i, p := range ev.Participants {
		participants[i] = tracking.ActiveParticipant{SID: p.SID, UserID: p.UserID}
	}
	_, err := a.svc.ReconcileRoom(ctx, tracking.ReconcileRoomInput{
		RoomSID:       ev.RoomSID,
		RoomID:        ev.RoomID,
		RoomCreatedAt: ev.RoomCreatedAt,
		Participants:  participants,
		At:            ev.At,
	})
	return err
}
