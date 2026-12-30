package push

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
)

func testAuthMW(claims httpx.UserClaims, authenticated bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !authenticated {
				http.Error(w, "Não autenticado", http.StatusUnauthorized)
				return
			}
			r = r.WithContext(withTestClaims(r.Context(), claims))
			next.ServeHTTP(w, r)
		})
	}
}

func withTestClaims(ctx context.Context, claims httpx.UserClaims) context.Context {
	h := httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
		return claims, nil
	})
	var out context.Context
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "tok"})
	req = req.WithContext(ctx)
	h(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		out = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), req)
	return out
}

func publicTestResolver(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("142.250.79.106")}, nil
}

func TestHandler_Config(t *testing.T) {
	claims := httpx.UserClaims{UserID: uuid.New(), Username: "ana"}

	t.Run("disabled", func(t *testing.T) {
		mux := http.NewServeMux()
		RegisterHandlers(mux, HandlerDeps{
			Repo:     &fakePushRepo{},
			AuthMW:   testAuthMW(claims, true),
			Enabled:  false,
			Resolver: publicTestResolver,
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/push/config", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Errorf("Cache-Control = %q, want private, no-store", got)
		}
		var body ConfigResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body.Enabled || body.PublicKey != "" {
			t.Errorf("body = %+v, want disabled with empty key", body)
		}
	})

	t.Run("enabled", func(t *testing.T) {
		mux := http.NewServeMux()
		RegisterHandlers(mux, HandlerDeps{
			Repo:      &fakePushRepo{},
			AuthMW:    testAuthMW(claims, true),
			Enabled:   true,
			PublicKey: "BPubKey",
			Resolver:  publicTestResolver,
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/push/config", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var body ConfigResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !body.Enabled || body.PublicKey != "BPubKey" {
			t.Errorf("body = %+v, want enabled BPubKey", body)
		}
	})
}

func TestHandler_UpsertSubscription(t *testing.T) {
	userID := uuid.New()
	claims := httpx.UserClaims{UserID: userID, Username: "ana"}
	validP256dh := base64.RawURLEncoding.EncodeToString(make([]byte, 65))
	validAuth := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	validBody := `{"endpoint":"https://fcm.googleapis.com/fcm/send/abc","p256dh":"` + validP256dh + `","auth":"` + validAuth + `"}`

	t.Run("unauthenticated returns 401", func(t *testing.T) {
		mux := http.NewServeMux()
		RegisterHandlers(mux, HandlerDeps{Repo: &fakePushRepo{}, AuthMW: testAuthMW(claims, false), Enabled: true, Resolver: publicTestResolver})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/push/subscriptions", strings.NewReader(validBody)))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("disabled returns 503", func(t *testing.T) {
		mux := http.NewServeMux()
		RegisterHandlers(mux, HandlerDeps{Repo: &fakePushRepo{}, AuthMW: testAuthMW(claims, true), Enabled: false, Resolver: publicTestResolver})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/push/subscriptions", strings.NewReader(validBody)))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})

	t.Run("ssrf endpoint returns 400", func(t *testing.T) {
		mux := http.NewServeMux()
		RegisterHandlers(mux, HandlerDeps{Repo: &fakePushRepo{}, AuthMW: testAuthMW(claims, true), Enabled: true, Resolver: publicTestResolver})
		body := `{"endpoint":"http://127.0.0.1/evil","p256dh":"` + validP256dh + `","auth":"` + validAuth + `"}`
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/push/subscriptions", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("valid upserts and returns 204", func(t *testing.T) {
		var saved UpsertPushSubscriptionParams
		repo := &fakePushRepo{
			upsertFn: func(_ context.Context, arg UpsertPushSubscriptionParams) error {
				saved = arg
				return nil
			},
		}
		mux := http.NewServeMux()
		RegisterHandlers(mux, HandlerDeps{Repo: repo, AuthMW: testAuthMW(claims, true), Enabled: true, Resolver: publicTestResolver})
		req := httptest.NewRequest(http.MethodPost, "/api/push/subscriptions", strings.NewReader(validBody))
		req.Header.Set("User-Agent", "Mozilla/5.0")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		if saved.UserID != userID || saved.Endpoint != "https://fcm.googleapis.com/fcm/send/abc" || saved.UserAgent != "Mozilla/5.0" {
			t.Errorf("saved = %+v", saved)
		}
	})
}

func TestHandler_DeleteSubscriptionOwnerScoped(t *testing.T) {
	userID := uuid.New()
	claims := httpx.UserClaims{UserID: userID, Username: "ana"}
	var deleted DeletePushSubscriptionByOwnerParams
	repo := &fakePushRepo{
		deleteByOwnerFn: func(_ context.Context, arg DeletePushSubscriptionByOwnerParams) error {
			deleted = arg
			return nil
		},
	}
	mux := http.NewServeMux()
	RegisterHandlers(mux, HandlerDeps{Repo: repo, AuthMW: testAuthMW(claims, true), Enabled: true, Resolver: publicTestResolver})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/push/subscriptions", strings.NewReader(`{"endpoint":"https://fcm.googleapis.com/fcm/send/abc"}`)))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if deleted.UserID != userID || deleted.Endpoint != "https://fcm.googleapis.com/fcm/send/abc" {
		t.Errorf("deleted = %+v, want user=%s", deleted, userID)
	}
}

func TestTruncateUserAgent_PreservesUTF8Runes(t *testing.T) {
	ua := strings.Repeat("á", maxUserAgentLen+10)
	got := truncateUserAgent(ua)
	if !utf8.ValidString(got) {
		t.Fatalf("truncated user agent is invalid UTF-8")
	}
	if len([]rune(got)) != maxUserAgentLen {
		t.Errorf("rune len = %d, want %d", len([]rune(got)), maxUserAgentLen)
	}
}
