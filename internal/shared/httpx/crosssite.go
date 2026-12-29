package httpx

import (
	"net/http"
	"slices"
	"strings"
)

const (
	crossSiteBlockedMessage = "Requisição entre sites bloqueada"
	voiceWebhookPath        = "/api/voice/webhook"
)

func CrossSiteGuard(next http.Handler, allowedOrigins []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isBlockedCrossSiteRequest(r, allowedOrigins) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, crossSiteBlockedMessage, http.StatusForbidden)
	})
}

func isBlockedCrossSiteRequest(r *http.Request, allowedOrigins []string) bool {
	if !isMutatingMethod(r.Method) {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return false
	}
	if isVoiceWebhook(r) {
		return false
	}
	return !isAllowlistedOrigin(r, allowedOrigins)
}

func isAllowlistedOrigin(r *http.Request, allowedOrigins []string) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	return slices.Contains(allowedOrigins, origin)
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func isVoiceWebhook(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == voiceWebhookPath
}
