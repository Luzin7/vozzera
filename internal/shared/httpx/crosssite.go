package httpx

import (
	"net/http"
	"strings"
)

const crossSiteBlockedMessage = "Requisição entre sites bloqueada"

var voiceWebhookRoutes = []pathRouteRule{
	{method: http.MethodPost, segments: []string{"api", "voice", "webhook"}},
}

func CrossSiteGuard(next http.Handler, allowedOrigins []string) http.Handler {
	allowlist := newOriginAllowlist(allowedOrigins)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isBlockedCrossSiteRequest(r, allowlist) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, crossSiteBlockedMessage, http.StatusForbidden)
	})
}

func isBlockedCrossSiteRequest(r *http.Request, allowlist originAllowlist) bool {
	if !isMutatingMethod(r.Method) {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return false
	}
	if isVoiceWebhook(r) {
		return false
	}
	return !allowlist.allows(r.Header.Get("Origin"))
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func isVoiceWebhook(r *http.Request) bool {
	return matchesAnyRoute(r, voiceWebhookRoutes)
}
