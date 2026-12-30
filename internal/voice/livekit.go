package voice

import (
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
)

const (
	roomDepartureTimeoutSeconds uint32 = 300
	tokenValidity                      = 30 * time.Minute
)

type TokenIssuer struct {
	apiKey    string
	apiSecret string
}

func NewTokenIssuer(apiKey, apiSecret string) *TokenIssuer {
	return &TokenIssuer{
		apiKey:    apiKey,
		apiSecret: apiSecret,
	}
}

func (ti *TokenIssuer) IssueToken(identity, room, displayName string) (string, error) {
	at := auth.NewAccessToken(ti.apiKey, ti.apiSecret)
	grant := &auth.VideoGrant{
		RoomJoin: true,
		Room:     room,
	}
	grant.SetCanPublishSources([]livekit.TrackSource{
		livekit.TrackSource_CAMERA,
		livekit.TrackSource_MICROPHONE,
		livekit.TrackSource_SCREEN_SHARE,
		livekit.TrackSource_SCREEN_SHARE_AUDIO,
	})
	at.SetVideoGrant(grant).
		SetRoomConfig(&livekit.RoomConfiguration{DepartureTimeout: roomDepartureTimeoutSeconds}).
		SetIdentity(identity).
		SetName(displayName).
		SetValidFor(tokenValidity)

	return at.ToJWT()
}
