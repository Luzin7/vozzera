package httpx

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"
)

type ctxKey int

const userKey ctxKey = 0

const (
	RoleUser  = "user"
	RoleMod   = "mod"
	RoleAdmin = "admin"
)

const SessionCookieName = "auth_token"

type UserClaims struct {
	UserID    uuid.UUID
	Username  string
	Role      string
	SessionID uuid.UUID
	ExpiresAt time.Time
	Refreshed bool
}

func (c UserClaims) CanModerate() bool {
	return c.Role == RoleAdmin || c.Role == RoleMod
}

type TokenParser func(ctx context.Context, token string) (UserClaims, error)

type AuthOption func(*authConfig)

type authConfig struct {
	refreshSession func(w http.ResponseWriter, claims UserClaims)
}

func WithSessionRefresher(refresh func(w http.ResponseWriter, claims UserClaims)) AuthOption {
	return func(cfg *authConfig) {
		cfg.refreshSession = refresh
	}
}

type sessionInvalidError interface {
	IsSessionInvalid() bool
}

func isSessionInvalid(err error) bool {
	var target sessionInvalidError
	return errors.As(err, &target) && target.IsSessionInvalid()
}

func Auth(parse TokenParser, opts ...AuthOption) func(http.Handler) http.Handler {
	cfg := authConfig{}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(SessionCookieName)
			if err != nil {
				http.Error(w, "Não autenticado", http.StatusUnauthorized)
				return
			}

			claims, err := parse(r.Context(), cookie.Value)
			if err != nil {
				writeAuthError(w, r, err)
				return
			}

			if claims.Refreshed && cfg.refreshSession != nil {
				cfg.refreshSession(w, claims)
			}

			ctx := context.WithValue(r.Context(), userKey, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	if isSessionInvalid(err) {
		http.Error(w, "Token inválido", http.StatusUnauthorized)
		return
	}
	log.Printf("auth.authenticate_session level=error path=%s err=%q", r.URL.Path, err)
	http.Error(w, "Serviço temporariamente indisponível", http.StatusServiceUnavailable)
}

func UserFromContext(ctx context.Context) (UserClaims, bool) {
	claims, ok := ctx.Value(userKey).(UserClaims)
	return claims, ok
}
