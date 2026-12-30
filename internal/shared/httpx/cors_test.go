package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const corsAllowedOrigin = "https://app.example.com"

func serveCORS(method, origin string) *httptest.ResponseRecorder {
	handler := CORS([]string{corsAllowedOrigin})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(method, "/api/rooms", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestCORS_AllowedOriginActualResponseExposesHeaders(t *testing.T) {
	w := serveCORS(http.MethodGet, corsAllowedOrigin)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	want := map[string]string{
		"Access-Control-Allow-Origin":      corsAllowedOrigin,
		"Access-Control-Allow-Credentials": "true",
		"Access-Control-Expose-Headers":    "X-Next-Before, X-Error-Code",
	}
	for header, value := range want {
		if got := w.Header().Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}
}

func TestCORS_PreflightReturnsNoContentWithAllowHeaders(t *testing.T) {
	w := serveCORS(http.MethodOptions, corsAllowedOrigin)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	want := map[string]string{
		"Access-Control-Allow-Origin":  corsAllowedOrigin,
		"Access-Control-Allow-Methods": "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		"Access-Control-Allow-Headers": "Content-Type, Authorization",
	}
	for header, value := range want {
		if got := w.Header().Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}
}

func TestCORS_DisallowedOriginIsForbiddenWithoutCORSHeaders(t *testing.T) {
	w := serveCORS(http.MethodGet, "https://evil.example.com")

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want empty", got)
	}
}

func TestCORS_NormalizesAllowlistAndIncomingOrigin(t *testing.T) {
	cases := []struct {
		name      string
		allowlist []string
		origin    string
		wantCode  int
	}{
		{
			name:      "allowlist with spaces uppercase and trailing slash",
			allowlist: []string{" https://APP.EXAMPLE.COM/ "},
			origin:    corsAllowedOrigin,
			wantCode:  http.StatusOK,
		},
		{
			name:      "incoming origin with trailing slash",
			allowlist: []string{corsAllowedOrigin},
			origin:    corsAllowedOrigin + "/",
			wantCode:  http.StatusOK,
		},
		{
			name:      "incoming origin uppercase with spaces",
			allowlist: []string{corsAllowedOrigin},
			origin:    " https://APP.EXAMPLE.COM ",
			wantCode:  http.StatusOK,
		},
		{
			name:      "blank incoming origin never matches blank allowlist entries",
			allowlist: []string{"", "   ", "/", corsAllowedOrigin},
			origin:    "   ",
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "slash only incoming origin never matches slash allowlist entry",
			allowlist: []string{"/", corsAllowedOrigin},
			origin:    "/",
			wantCode:  http.StatusForbidden,
		},
		{
			name:      "null origin is never allowed or echoed",
			allowlist: []string{corsAllowedOrigin},
			origin:    "null",
			wantCode:  http.StatusForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := CORS(tc.allowlist)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequest(http.MethodGet, "/api/rooms", nil)
			req.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)

			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", w.Code, tc.wantCode)
			}
			wantACAO := ""
			if tc.wantCode == http.StatusOK {
				wantACAO = tc.origin
			}
			if got := w.Header().Get("Access-Control-Allow-Origin"); got != wantACAO {
				t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, wantACAO)
			}
		})
	}
}
