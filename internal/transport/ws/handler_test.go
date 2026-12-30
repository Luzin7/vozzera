package ws

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const testOrigin = "https://vozzera.test"

func TestConnectTopics_Member(t *testing.T) {
	userID := uuid.New()
	got := connectTopics(httpx.UserClaims{UserID: userID, Role: httpx.RoleUser})

	want := []realtime.Topic{realtime.GlobalPresenceTopic, realtime.MemberRoomListTopic, realtime.UserTopic(userID)}
	if !slices.Equal(got, want) {
		t.Errorf("connectTopics = %v, want %v", got, want)
	}
}

func TestConnectTopics_Staff(t *testing.T) {
	userID := uuid.New()
	got := connectTopics(httpx.UserClaims{UserID: userID, Role: httpx.RoleMod})

	want := []realtime.Topic{realtime.GlobalPresenceTopic, realtime.StaffRoomListTopic, realtime.UserTopic(userID)}
	if !slices.Equal(got, want) {
		t.Errorf("connectTopics = %v, want %v", got, want)
	}
}

func TestHandler_RevokedSessionClosesSocketWith4001(t *testing.T) {
	hub := realtime.NewHub()
	go hub.Run()
	sessionID := uuid.New()
	conn := connectedSocket(t, hub, sessionID)

	if err := hub.Revoke(context.Background(), sessionID); err != nil {
		t.Fatalf("Revoke erro: %v", err)
	}

	assertCloseCode(t, conn, realtime.CloseSessionRevoked)
}

func TestHandler_ServerShutdownClosesSocketWithGoingAway(t *testing.T) {
	hub := realtime.NewHub()
	go hub.Run()
	conn := connectedSocket(t, hub, uuid.New())

	if err := hub.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown erro: %v", err)
	}

	assertCloseCode(t, conn, websocket.CloseGoingAway)
}

type subscribeBarrier chan struct{}

func (b subscribeBarrier) OnConnect(*realtime.Client) []realtime.Envelope {
	close(b)
	return nil
}

func connectedSocket(t *testing.T, hub *realtime.Hub, sessionID uuid.UUID) *websocket.Conn {
	t.Helper()
	subscribed := make(chan struct{})
	handler, err := NewHandler(HandlerDeps{
		Registerer:        hub,
		Router:            NewRouter(),
		SnapshotProviders: []SnapshotProvider{subscribeBarrier(subscribed)},
		AllowedOrigins:    []string{testOrigin},
	})
	if err != nil {
		t.Fatalf("NewHandler erro: %v", err)
	}
	authenticated := httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
		return httpx.UserClaims{UserID: uuid.New(), Username: "alice", Role: httpx.RoleUser, SessionID: sessionID}, nil
	})
	server := httptest.NewServer(authenticated(handler))
	t.Cleanup(server.Close)

	header := http.Header{}
	header.Set("Origin", testOrigin)
	header.Set("Cookie", httpx.SessionCookieName+"=sessao")
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), header)
	if err != nil {
		t.Fatalf("Dial erro: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	select {
	case <-subscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("socket não foi registrado no hub")
	}

	return conn
}

func assertCloseCode(t *testing.T, conn *websocket.Conn, want int) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue
		}
		var closeErr *websocket.CloseError
		if !errors.As(err, &closeErr) {
			t.Fatalf("leitura terminou sem frame de fechamento: %v", err)
		}
		if closeErr.Code != want {
			t.Errorf("código de fechamento = %d, want %d", closeErr.Code, want)
		}
		return
	}
}
