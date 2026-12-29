package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func crossSiteRequest(method, path, headerValue string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Sec-Fetch-Site", headerValue)
	return r
}

func TestCrossSiteGuard_BlocksMutatingCrossSiteRequests(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h), crossSiteRequest(method, "/api/rooms/room-1", "cross-site"))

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

func TestCrossSiteGuard_HeaderValueIsCaseInsensitive(t *testing.T) {
	for _, value := range []string{"cross-site", "Cross-Site", "CROSS-SITE", " cross-site "} {
		t.Run(value, func(t *testing.T) {
			h, _ := recordingHandler()
			w := serve(CrossSiteGuard(h), crossSiteRequest(http.MethodPost, "/api/login", value))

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
			w := serve(CrossSiteGuard(h), crossSiteRequest(method, "/api/rooms", "cross-site"))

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
			w := serve(CrossSiteGuard(h), crossSiteRequest(http.MethodPost, "/api/login", value))

			if w.Code != http.StatusOK || !*called {
				t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
			}
		})
	}
}

func TestCrossSiteGuard_AllowsMissingHeader(t *testing.T) {
	h, called := recordingHandler()
	w := serve(CrossSiteGuard(h), httptest.NewRequest(http.MethodPost, "/api/login", nil))

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestCrossSiteGuard_ExemptsVoiceWebhookPost(t *testing.T) {
	h, called := recordingHandler()
	w := serve(CrossSiteGuard(h), crossSiteRequest(http.MethodPost, "/api/voice/webhook", "cross-site"))

	if w.Code != http.StatusOK || !*called {
		t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
	}
}

func TestCrossSiteGuard_WebhookExemptionIsPostOnly(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(CrossSiteGuard(h), crossSiteRequest(method, "/api/voice/webhook", "cross-site"))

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
			w := serve(CrossSiteGuard(h), crossSiteRequest(http.MethodPost, path, "cross-site"))

			if w.Code != http.StatusForbidden || *called {
				t.Fatalf("código = %d, handler chamado = %v, want 403 e false", w.Code, *called)
			}
		})
	}
}
