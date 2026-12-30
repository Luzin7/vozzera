package httpx

import (
	"mime"
	"net/http"
	"net/url"
	"strings"
)

const (
	unsupportedMediaTypeMessage = "Content-Type deve ser application/json"
	pathParamSegment            = "{}"
)

type pathRouteRule struct {
	method   string
	segments []string
}

var jsonRouteRules = []pathRouteRule{
	{method: http.MethodPost, segments: []string{"api", "register"}},
	{method: http.MethodPost, segments: []string{"api", "login"}},
	{method: http.MethodPost, segments: []string{"api", "forgot-password"}},
	{method: http.MethodPost, segments: []string{"api", "reset-password"}},
	{method: http.MethodPatch, segments: []string{"api", "me"}},
	{method: http.MethodPatch, segments: []string{"api", "me", "timezone"}},
	{method: http.MethodPost, segments: []string{"api", "activity", "app-open"}},
	{method: http.MethodPost, segments: []string{"api", "rooms"}},
	{method: http.MethodPatch, segments: []string{"api", "rooms", pathParamSegment}},
	{method: http.MethodPatch, segments: []string{"api", "rooms", pathParamSegment, "messages", pathParamSegment}},
	{method: http.MethodPost, segments: []string{"api", "rooms", pathParamSegment, "messages", pathParamSegment, "reactions"}},
	{method: http.MethodDelete, segments: []string{"api", "rooms", pathParamSegment, "messages", pathParamSegment, "reactions"}},
	{method: http.MethodPost, segments: []string{"api", "voice", "token"}},
	{method: http.MethodPost, segments: []string{"api", "push", "subscriptions"}},
	{method: http.MethodDelete, segments: []string{"api", "push", "subscriptions"}},
	{method: http.MethodPost, segments: []string{"api", "dms"}},
	{method: http.MethodPatch, segments: []string{"api", "dms", pathParamSegment, "messages", pathParamSegment}},
	{method: http.MethodPost, segments: []string{"api", "dms", pathParamSegment, "messages", pathParamSegment, "reactions"}},
	{method: http.MethodDelete, segments: []string{"api", "dms", pathParamSegment, "messages", pathParamSegment, "reactions"}},
}

func JSONContentTypeGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requiresJSONContentType(r) {
			next.ServeHTTP(w, r)
			return
		}
		if !hasJSONMediaType(r.Header.Get("Content-Type")) {
			http.Error(w, unsupportedMediaTypeMessage, http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func requiresJSONContentType(r *http.Request) bool {
	return matchesAnyRoute(r, jsonRouteRules)
}

func matchesAnyRoute(r *http.Request, rules []pathRouteRule) bool {
	segments, ok := escapedPathSegments(r.URL.EscapedPath())
	if !ok {
		return false
	}
	for _, rule := range rules {
		if rule.matches(r.Method, segments) {
			return true
		}
	}
	return false
}

func (rule pathRouteRule) matches(method string, segments []string) bool {
	if rule.method != method || len(rule.segments) != len(segments) {
		return false
	}
	for i, expected := range rule.segments {
		actual := segments[i]
		if expected == pathParamSegment {
			if actual == "" {
				return false
			}
			continue
		}
		if actual != expected {
			return false
		}
	}
	return true
}

func escapedPathSegments(escapedPath string) ([]string, bool) {
	rawSegments := strings.Split(strings.TrimPrefix(escapedPath, "/"), "/")
	segments := make([]string, 0, len(rawSegments))
	for _, raw := range rawSegments {
		decoded, err := url.PathUnescape(raw)
		if err != nil {
			return nil, false
		}
		segments = append(segments, decoded)
	}
	return segments, true
}

func hasJSONMediaType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mediaType == "application/json"
}
