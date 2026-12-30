package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeSessionInvalidError struct {
	err     error
	invalid bool
}

func (e fakeSessionInvalidError) Error() string {
	return e.err.Error()
}

func (e fakeSessionInvalidError) IsSessionInvalid() bool {
	return e.invalid
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	origOutput := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(origOutput) })
	return &logs
}

func newAuthedRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "session-token"})
	return req
}

func TestAuth_MissingCookieReturns401(t *testing.T) {
	handler := Auth(func(context.Context, string) (UserClaims, error) {
		t.Fatal("parser não deveria ser chamado sem cookie")
		return UserClaims{}, nil
	})(okHandler())

	w := serve(handler, httptest.NewRequest(http.MethodGet, "/api/me", nil))

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuth_SessionInvalidErrorReturns401(t *testing.T) {
	handler := Auth(func(context.Context, string) (UserClaims, error) {
		return UserClaims{}, fakeSessionInvalidError{err: errors.New("sessão expirada"), invalid: true}
	})(okHandler())

	w := serve(handler, newAuthedRequest())

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuth_WrappedSessionInvalidErrorReturns401(t *testing.T) {
	handler := Auth(func(context.Context, string) (UserClaims, error) {
		inner := fakeSessionInvalidError{err: errors.New("sessão expirada"), invalid: true}
		return UserClaims{}, fmt.Errorf("auth failed: %w", inner)
	})(okHandler())

	w := serve(handler, newAuthedRequest())

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuth_SessionInvalidFalseReturns503(t *testing.T) {
	logs := captureLogs(t)

	handler := Auth(func(context.Context, string) (UserClaims, error) {
		return UserClaims{}, fakeSessionInvalidError{err: errors.New("falha transitória"), invalid: false}
	})(okHandler())

	w := serve(handler, newAuthedRequest())

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
	if !strings.Contains(logs.String(), "auth.authenticate_session") {
		t.Fatalf("log sem step esperado: %q", logs.String())
	}
}

func TestAuth_TransientErrorReturns503AndLogsContextWithoutClearingCookie(t *testing.T) {
	logs := captureLogs(t)

	handler := Auth(func(context.Context, string) (UserClaims, error) {
		return UserClaims{}, errors.New("connection reset by peer")
	})(okHandler())

	w := serve(handler, newAuthedRequest())

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
	if cookies := w.Header().Values("Set-Cookie"); len(cookies) != 0 {
		t.Fatalf("Set-Cookie não deveria ser enviado em 503, got %v", cookies)
	}
	logOutput := logs.String()
	for _, want := range []string{"auth.authenticate_session", `path="/api/me"`, "connection reset by peer"} {
		if !strings.Contains(logOutput, want) {
			t.Fatalf("log sem %q: %q", want, logOutput)
		}
	}
}

func TestAuth_SessionRefresherCalledOnlyWhenRefreshed(t *testing.T) {
	cases := map[string]struct {
		refreshed bool
		wantCalls int
	}{
		"refreshed":     {refreshed: true, wantCalls: 1},
		"not_refreshed": {refreshed: false, wantCalls: 0},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			calls := 0
			handler := Auth(func(context.Context, string) (UserClaims, error) {
				return UserClaims{Refreshed: tc.refreshed}, nil
			}, WithSessionRefresher(func(w http.ResponseWriter, claims UserClaims) {
				calls++
			}))(okHandler())

			w := serve(handler, newAuthedRequest())

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
			}
			if calls != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}
