package auth

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/profile"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

type ProfileNotifier interface {
	ProfileChanged(context.Context, uuid.UUID) error
}

type ProfileBroadcaster struct {
	repo      ProfileReader
	publisher realtime.Publisher
}

func NewProfileBroadcaster(repo ProfileReader, publisher realtime.Publisher) *ProfileBroadcaster {
	return &ProfileBroadcaster{repo: repo, publisher: publisher}
}

func (b *ProfileBroadcaster) ProfileChanged(ctx context.Context, id uuid.UUID) error {
	user, err := b.repo.GetPublicProfile(ctx, id)
	if err != nil {
		return err
	}
	data, err := json.Marshal(struct {
		UserID      uuid.UUID `json:"user_id"`
		Username    string    `json:"username"`
		DisplayName string    `json:"display_name"`
		Bio         string    `json:"bio"`
		StatusText  string    `json:"status_text"`
		AvatarURL   string    `json:"avatar_url"`
	}{UserID: id, Username: user.Username, DisplayName: user.DisplayName, Bio: user.Bio, StatusText: user.StatusText, AvatarURL: profile.AvatarURL(id, user.AvatarKey, user.AvatarVersion)})
	if err != nil {
		return err
	}
	return b.publisher.Publish(ctx, realtime.GlobalPresenceTopic, realtime.Envelope{V: 1, Type: "user.profile.updated", Topic: realtime.GlobalPresenceTopic, TS: time.Now(), Data: data})
}

func notifyProfile(ctx context.Context, notifier ProfileNotifier, userID uuid.UUID) {
	if notifier == nil {
		return
	}
	notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := notifier.ProfileChanged(notifyCtx, userID); err != nil {
		log.Printf("profile.notify_failed user=%s err=%q", userID, err)
	}
}
