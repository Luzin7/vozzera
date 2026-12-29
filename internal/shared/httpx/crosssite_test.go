package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var allowedCrossSiteOrigins = []string{testOrigin}

func crossSiteRequest(method, path, headerValue string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Sec-Fetch-Site", headerValue)
	return r
}

func crossSiteOriginRequest(method, path, origin string) *http.Request {
	r := crossSiteRequest(method, path, "cross-site")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	return r
}

func TestCrossSiteGuard_BlocksMutatingCrossSiteRequestsWithoutOrigin(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteRequest(method, "/api/rooms/room-1", "cross-site"))

			if w.Code != http.StatusForbidden {
				t.Fatalf("código = %d, want 403", w.Code)
			}
			if !strings.Contains(w.Body.String(), "Requisição entre sites bloqueada") {
				t.Errorf("corpo = %q, want mensagem em pt-BR", w.Body.String())
			}
			if *called {
				t.Error("handler chamado após 403")
			}
		})
	}
}

func TestCrossSiteGuard_AllowsAllowlistedOriginOnMutatingRequests(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteOriginRequest(method, "/api/rooms/room-1", testOrigin))

			if w.Code != http.StatusOK || !*called {
				t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
			}
		})
	}
}

func TestCrossSiteGuard_AllowsOriginFromMultipleAllowedOrigins(t *testing.T) {
	h, called := recordingHandler()
	allowlist := []string{"https://preview.vozzera.example", testOrigin}
	w := serve(CrossSiteGuard(h, allowlist), crossSiteOriginRequest(http.MethodPost, "/api/login", testOrigin))

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestCrossSiteGuard_RejectsUnlistedOrigin(t *testing.T) {
	for _, origin := range []string{
		"https://evil.example",
		"https://vozzera.vercel.app.evil.example",
		"http://vozzera.vercel.app",
		"https://vozzera.vercel.app/",
		"https://VOZZERA.vercel.app",
		"null",
	} {
		t.Run(origin, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteOriginRequest(http.MethodPost, "/api/login", origin))

			if w.Code != http.StatusForbidden || *called {
				t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
			}
			if !strings.Contains(w.Body.String(), "Requisição entre sites bloqueada") {
				t.Errorf("corpo = %q, want mensagem em pt-BR", w.Body.String())
			}
		})
	}
}

func TestCrossSiteGuard_EmptyAllowlistRejectsEveryOrigin(t *testing.T) {
	h, called := recordingHandler()
	w := serve(CrossSiteGuard(h, nil), crossSiteOriginRequest(http.MethodPost, "/api/login", testOrigin))

	if w.Code != http.StatusForbidden || *called {
		t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
	}
}

func TestCrossSiteGuard_MissingOriginNeverMatchesEmptyAllowlistEntry(t *testing.T) {
	h, called := recordingHandler()
	allowlist := []string{"", testOrigin}
	w := serve(CrossSiteGuard(h, allowlist), crossSiteRequest(http.MethodPost, "/api/login", "cross-site"))

	if w.Code != http.StatusForbidden || *called {
		t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
	}
}

func TestCrossSiteGuard_HeaderValueIsCaseInsensitive(t *testing.T) {
	for _, value := range []string{"cross-site", "Cross-Site", "CROSS-SITE", " cross-site "} {
		t.Run(value, func(t *testing.T) {
			h, _ := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteRequest(http.MethodPost, "/api/login", value))

			if w.Code != http.StatusForbidden {
				t.Fatalf("código = %d, want 403", w.Code)
			}
		})
	}
}

func TestCrossSiteGuard_AllowsNonMutatingMethods(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteRequest(method, "/api/rooms", "cross-site"))

			if w.Code != http.StatusOK || !*called {
				t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
			}
		})
	}
}

func TestCrossSiteGuard_AllowsOtherHeaderValues(t *testing.T) {
	for _, value := range []string{"same-origin", "same-site", "none", "Cross-Site-Other", ""} {
		t.Run(value, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteRequest(http.MethodPost, "/api/login", value))

			if w.Code != http.StatusOK || !*called {
				t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
			}
		})
	}
}

func TestCrossSiteGuard_AllowsMissingHeader(t *testing.T) {
	h, called := recordingHandler()
	w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), httptest.NewRequest(http.MethodPost, "/api/login", nil))

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestCrossSiteGuard_ExemptsVoiceWebhookPostWithoutOrigin(t *testing.T) {
	h, called := recordingHandler()
	w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteRequest(http.MethodPost, "/api/voice/webhook", "cross-site"))

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestCrossSiteGuard_ExemptsVoiceWebhookPostWithAnyOrigin(t *testing.T) {
	h, called := recordingHandler()
	w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteOriginRequest(http.MethodPost, "/api/voice/webhook", "https://livekit.example"))

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestCrossSiteGuard_WebhookExemptionIsPostOnly(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteRequest(method, "/api/voice/webhook", "cross-site"))

			if w.Code != http.StatusForbidden || *called {
				t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
			}
		})
	}
}

func TestCrossSiteGuard_OtherVoicePathsAreNotExempt(t *testing.T) {
	for _, path := range []string{"/api/voice/token", "/api/voice/webhook/extra", "/api/voice/webhooks"} {
		t.Run(path, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h, allowedCrossSiteOrigins), crossSiteRequest(http.MethodPost, path, "cross-site"))

			if w.Code != http.StatusForbidden || *called {
				t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
			}
		})
	}
}
