package presence

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

type profileStatsStub struct{ user realtime.UserPresence }

func (s profileStatsStub) TotalUsers(context.Context) (int64, error) { return 1, nil }
func (s profileStatsStub) ListUsers(context.Context) ([]realtime.UserPresence, error) {
	return []realtime.UserPresence{s.user}, nil
}

func TestPresenceIncludesOnlineProfile(t *testing.T) {
	id := uuid.New()
	user := realtime.UserPresence{UserID: id, Username: "carol", DisplayName: "Carol", AvatarURL: "/avatar?v=1", StatusText: "oi"}
	svc := NewService(&fakePublisher{}, profileStatsStub{user: user})
	svc.HandleClientConnected(id, user.Username)
	w := httptest.NewRecorder()
	(&Handler{svc: svc}).handlePresence(w, httptest.NewRequest("GET", "/api/presence", nil))
	var snapshot PresenceSnapshotPayload
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.OnlineUsers) != 1 || snapshot.OnlineUsers[0].DisplayName != "Carol" || snapshot.OnlineUsers[0].AvatarURL != "/avatar?v=1" {
		t.Fatalf("snapshot=%+v", snapshot)
	}
}
