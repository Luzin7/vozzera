package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func recordingHandler() (http.Handler, *bool) {
	called := false
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}), &called
}

func crossSiteLoginRequest(clientIP string) *http.Request {
	r := loginRequest(http.MethodPost, clientIP)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Del("Origin")
	return r
}

func allowlistedOriginLoginRequest(clientIP string) *http.Request {
	r := loginRequest(http.MethodPost, clientIP)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	return r
}

func TestEdgeMiddleware_AllowlistedOriginCrossSiteLoginReachesHandler(t *testing.T) {
	h, called := recordingHandler()
	edge := EdgeMiddleware(h, []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	w := serve(edge, allowlistedOriginLoginRequest("203.0.113.1"))

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestEdgeMiddleware_MissingOriginCrossSiteLoginRejected(t *testing.T) {
	h, called := recordingHandler()
	edge := EdgeMiddleware(h, []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	w := serve(edge, crossSiteLoginRequest("203.0.113.1"))

	if w.Code != http.StatusForbidden || *called {
		t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
	}
}

func TestEdgeMiddleware_UnlistedOriginCrossSiteLoginRejected(t *testing.T) {
	h, called := recordingHandler()
	edge := EdgeMiddleware(h, []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	r := allowlistedOriginLoginRequest("203.0.113.1")
	r.Header.Set("Origin", "https://evil.example")
	w := serve(edge, r)

	if w.Code != http.StatusForbidden || *called {
		t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
	}
}

func TestEdgeMiddleware_CrossSiteRejectionPrecedesJSONGuard(t *testing.T) {
	h := EdgeMiddleware(okHandler(), []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	r := crossSiteLoginRequest("203.0.113.1")
	r.Header.Del("Content-Type")
	w := serve(h, r)

	if w.Code != http.StatusForbidden {
		t.Fatalf("código = %d, want 403", w.Code)
	}
}

func TestEdgeMiddleware_BlockedCrossSiteDoesNotConsumeRateLimit(t *testing.T) {
	h := EdgeMiddleware(okHandler(), []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	blocked := serve(h, crossSiteLoginRequest("203.0.113.1"))
	allowed := serve(h, loginRequest(http.MethodPost, "203.0.113.1"))
	limited := serve(h, loginRequest(http.MethodPost, "203.0.113.1"))

	if blocked.Code != http.StatusForbidden || allowed.Code != http.StatusOK || limited.Code != http.StatusTooManyRequests {
		t.Fatalf("códigos = %d, %d e %d, want 403, 200 e 429", blocked.Code, allowed.Code, limited.Code)
	}
}

func TestEdgeMiddleware_RateLimitPrecedesJSONGuard(t *testing.T) {
	h := EdgeMiddleware(okHandler(), []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	serve(h, loginRequest(http.MethodPost, "203.0.113.1"))
	withoutContentType := loginRequest(http.MethodPost, "203.0.113.1")
	withoutContentType.Header.Del("Content-Type")
	w := serve(h, withoutContentType)

	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("código = %d, want 429", w.Code)
	}
}

func TestEdgeMiddleware_UnsupportedMediaTypeCarriesCORS(t *testing.T) {
	h := EdgeMiddleware(okHandler(), []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	r := loginRequest(http.MethodPost, "203.0.113.1")
	r.Header.Del("Content-Type")
	w := serve(h, r)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("código = %d, want 415", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != testOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, testOrigin)
	}
}

func TestEdgeMiddleware_CrossSiteWebhookReachesHandler(t *testing.T) {
	h, called := recordingHandler()
	edge := EdgeMiddleware(h, []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	r := pathRequest(http.MethodPost, "/api/voice/webhook", "203.0.113.1")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Origin", testOrigin)
	w := serve(edge, r)

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestEdgeMiddleware_ExemptRoutesReachHandlerWithoutJSONContentType(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/logout"},
		{http.MethodPost, "/api/me/avatar"},
		{http.MethodPost, "/api/uploads"},
		{http.MethodDelete, "/api/rooms/room-1"},
		{http.MethodDelete, "/api/rooms/room-1/messages/msg-1"},
		{http.MethodGet, "/api/health"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			h, called := recordingHandler()
			edge := EdgeMiddleware(h, []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

			w := serve(edge, pathRequest(tc.method, tc.path, "203.0.113.1"))

			if w.Code != http.StatusOK || !*called {
				t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
			}
		})
	}
}

func TestEdgeMiddleware_EnforcedRouteReachesHandlerWithJSONContentType(t *testing.T) {
	h, called := recordingHandler()
	edge := EdgeMiddleware(h, []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	r := pathRequest(http.MethodDelete, "/api/rooms/room-1/messages/msg-1/reactions", "203.0.113.1")
	r.Header.Set("Content-Type", "application/json")
	w := serve(edge, r)

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestEdgeMiddleware_EnforcedRouteWithoutJSONContentTypeStopsBeforeHandler(t *testing.T) {
	h, called := recordingHandler()
	edge := EdgeMiddleware(h, []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	r := pathRequest(http.MethodDelete, "/api/rooms/room-1/messages/msg-1/reactions", "203.0.113.1")
	r.Header.Set("Content-Type", "text/plain")
	w := serve(edge, r)

	if w.Code != http.StatusUnsupportedMediaType || *called {
		t.Fatalf("código = %d, handler chamado = %v, want 415 e false", w.Code, *called)
	}
}

func TestEdgeMiddleware_RejectedRequestCarriesSecurityHeaders(t *testing.T) {
	h := EdgeMiddleware(okHandler(), []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	w := serve(h, crossSiteLoginRequest("203.0.113.1"))

	if w.Code != http.StatusForbidden {
		t.Fatalf("código = %d, want 403", w.Code)
	}
	if got := w.Header().Get("Content-Security-Policy"); got != securityCSP {
		t.Errorf("Content-Security-Policy = %q, want %q", got, securityCSP)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want %q", got, "nosniff")
	}
}

func TestEdgeMiddleware_DisallowedOriginRejectedBeforeCrossSiteGuard(t *testing.T) {
	h := EdgeMiddleware(okHandler(), []string{testOrigin}, oneLoginPerMinute("CF-Connecting-IP"))

	r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	r.RemoteAddr = "10.0.0.1:4321"
	r.Header.Set("CF-Connecting-IP", "203.0.113.1")
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := serve(h, r)

	if w.Code != http.StatusForbidden {
		t.Fatalf("código = %d, want 403", w.Code)
	}
	if got := w.Body.String(); got != "Origem não permitida\n" {
		t.Errorf("corpo = %q, want %q", got, "Origem não permitida\n")
	}
}
