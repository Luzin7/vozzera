package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/auth"
	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type stubAuthRepo struct {
	auth.Repository
	getSession   func(context.Context, uuid.UUID) (auth.GetSessionByIDRow, error)
	touchSession func(context.Context, auth.TouchSessionParams) (int64, error)
}

func (r *stubAuthRepo) GetSessionByID(ctx context.Context, id uuid.UUID) (auth.GetSessionByIDRow, error) {
	return r.getSession(ctx, id)
}

func (r *stubAuthRepo) TouchSession(ctx context.Context, arg auth.TouchSessionParams) (int64, error) {
	return r.touchSession(ctx, arg)
}

func serveAuthed(handler func(http.Handler) http.Handler, cookieValue string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	if cookieValue != "" {
		req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: cookieValue})
	}
	w := httptest.NewRecorder()
	handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(w, req)
	return w
}

func TestNewAuthMiddleware_WithinTouchWindowRefreshesCookie(t *testing.T) {
	sessionID := uuid.New()
	ttl := 2 * time.Hour
	touched := false
	repo := &stubAuthRepo{
		getSession: func(context.Context, uuid.UUID) (auth.GetSessionByIDRow, error) {
			return auth.GetSessionByIDRow{
				ID:        sessionID,
				UserID:    uuid.New(),
				Username:  "alice",
				Role:      httpx.RoleUser,
				ExpiresAt: time.Now().Add(30 * time.Minute),
			}, nil
		},
		touchSession: func(context.Context, auth.TouchSessionParams) (int64, error) {
			touched = true
			return 1, nil
		},
	}

	mw := newAuthMiddleware(auth.NewSessionAuthenticator(repo, time.Hour, ttl))
	w := serveAuthed(mw, sessionID.String())

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if !touched {
		t.Fatal("TouchSession deveria ter sido chamado dentro da janela")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("cookies = %d, want 2 (%v)", len(cookies), w.Header().Values("Set-Cookie"))
	}
	if cookies[0].Partitioned || cookies[0].MaxAge >= 0 {
		t.Errorf("primeiro cookie deveria expirar variante sem partição: %+v", cookies[0])
	}
	refreshed := cookies[1]
	if refreshed.Name != httpx.SessionCookieName || refreshed.Value != sessionID.String() {
		t.Errorf("cookie inesperado: %+v", refreshed)
	}
	minMaxAge := int((ttl - 2*time.Second).Seconds())
	maxMaxAge := int(ttl.Seconds())
	if refreshed.MaxAge < minMaxAge || refreshed.MaxAge > maxMaxAge {
		t.Errorf("MaxAge = %d, esperado entre %d e %d", refreshed.MaxAge, minMaxAge, maxMaxAge)
	}
	if !refreshed.HttpOnly || !refreshed.Secure || refreshed.SameSite != http.SameSiteNoneMode || !refreshed.Partitioned {
		t.Errorf("atributos do cookie não batem com login: %+v", refreshed)
	}
}

func TestNewAuthMiddleware_OutsideTouchWindowDoesNotEmitSetCookie(t *testing.T) {
	sessionID := uuid.New()
	repo := &stubAuthRepo{
		getSession: func(context.Context, uuid.UUID) (auth.GetSessionByIDRow, error) {
			return auth.GetSessionByIDRow{
				ID:        sessionID,
				UserID:    uuid.New(),
				Username:  "alice",
				Role:      httpx.RoleUser,
				ExpiresAt: time.Now().Add(90 * time.Minute),
			}, nil
		},
		touchSession: func(context.Context, auth.TouchSessionParams) (int64, error) {
			t.Fatal("TouchSession não deveria ser chamado fora da janela")
			return 0, nil
		},
	}

	mw := newAuthMiddleware(auth.NewSessionAuthenticator(repo, time.Hour, 2*time.Hour))
	w := serveAuthed(mw, sessionID.String())

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if cookies := w.Header().Values("Set-Cookie"); len(cookies) != 0 {
		t.Fatalf("Set-Cookie redundante fora da janela: %v", cookies)
	}
}

func TestNewAuthMiddleware_TransientDBErrorsReturn503WithoutClearingCookie(t *testing.T) {
	sessionID := uuid.New()
	cases := map[string]*stubAuthRepo{
		"get_session_timeout": {
			getSession: func(context.Context, uuid.UUID) (auth.GetSessionByIDRow, error) {
				return auth.GetSessionByIDRow{}, context.DeadlineExceeded
			},
		},
		"touch_session_error": {
			getSession: func(context.Context, uuid.UUID) (auth.GetSessionByIDRow, error) {
				return auth.GetSessionByIDRow{
					ID:        sessionID,
					UserID:    uuid.New(),
					Username:  "alice",
					Role:      httpx.RoleUser,
					ExpiresAt: time.Now().Add(30 * time.Minute),
				}, nil
			},
			touchSession: func(context.Context, auth.TouchSessionParams) (int64, error) {
				return 0, errors.New("connection reset by peer")
			},
		},
	}

	for name, repo := range cases {
		t.Run(name, func(t *testing.T) {
			mw := newAuthMiddleware(auth.NewSessionAuthenticator(repo, time.Hour, 2*time.Hour))
			w := serveAuthed(mw, sessionID.String())

			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
			}
			if cookies := w.Header().Values("Set-Cookie"); len(cookies) != 0 {
				t.Fatalf("Set-Cookie não deveria ser enviado em 503: %v", cookies)
			}
		})
	}
}

func TestNewAuthMiddleware_InvalidSessionsReturn401(t *testing.T) {
	cases := map[string]struct {
		cookie string
		repo   *stubAuthRepo
	}{
		"missing_cookie": {
			cookie: "",
			repo:   &stubAuthRepo{},
		},
		"malformed_uuid": {
			cookie: "not-a-uuid",
			repo:   &stubAuthRepo{},
		},
		"not_found": {
			cookie: uuid.NewString(),
			repo: &stubAuthRepo{
				getSession: func(context.Context, uuid.UUID) (auth.GetSessionByIDRow, error) {
					return auth.GetSessionByIDRow{}, pgx.ErrNoRows
				},
			},
		},
		"expired": {
			cookie: uuid.NewString(),
			repo: &stubAuthRepo{
				getSession: func(context.Context, uuid.UUID) (auth.GetSessionByIDRow, error) {
					return auth.GetSessionByIDRow{ExpiresAt: time.Now().Add(-time.Minute)}, nil
				},
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mw := newAuthMiddleware(auth.NewSessionAuthenticator(tc.repo, time.Hour, 2*time.Hour))
			w := serveAuthed(mw, tc.cookie)

			if w.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
			}
		})
	}
}
