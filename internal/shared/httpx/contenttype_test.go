package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var enforcedJSONRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/register"},
	{http.MethodPost, "/api/login"},
	{http.MethodPost, "/api/forgot-password"},
	{http.MethodPost, "/api/reset-password"},
	{http.MethodPatch, "/api/me"},
	{http.MethodPatch, "/api/me/timezone"},
	{http.MethodPost, "/api/activity/app-open"},
	{http.MethodPost, "/api/rooms"},
	{http.MethodPatch, "/api/rooms/room-1"},
	{http.MethodPatch, "/api/rooms/room-1/messages/msg-1"},
	{http.MethodPost, "/api/rooms/room-1/messages/msg-1/reactions"},
	{http.MethodDelete, "/api/rooms/room-1/messages/msg-1/reactions"},
	{http.MethodPost, "/api/voice/token"},
	{http.MethodPost, "/api/push/subscriptions"},
	{http.MethodDelete, "/api/push/subscriptions"},
	{http.MethodPost, "/api/dms"},
	{http.MethodPatch, "/api/dms/dm-1/messages/msg-1"},
	{http.MethodPost, "/api/dms/dm-1/messages/msg-1/reactions"},
	{http.MethodDelete, "/api/dms/dm-1/messages/msg-1/reactions"},
}

func TestJSONContentTypeGuard_RejectsMissingContentTypeOnEveryEnforcedRoute(t *testing.T) {
	for _, route := range enforcedJSONRoutes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(JSONContentTypeGuard(h), httptest.NewRequest(route.method, route.path, nil))

			if w.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("código = %d, want 415", w.Code)
			}
			if !strings.Contains(w.Body.String(), "Content-Type deve ser application/json") {
				t.Errorf("corpo = %q, want mensagem em pt-BR", w.Body.String())
			}
			if *called {
				t.Error("handler chamado após 415")
			}
		})
	}
}

func TestJSONContentTypeGuard_AcceptsJSONOnEveryEnforcedRoute(t *testing.T) {
	for _, route := range enforcedJSONRoutes {
		for _, contentType := range []string{"application/json", "application/json; charset=utf-8", "Application/JSON"} {
			t.Run(route.method+" "+route.path+" "+contentType, func(t *testing.T) {
				h, called := recordingHandler()
				r := httptest.NewRequest(route.method, route.path, nil)
				r.Header.Set("Content-Type", contentType)
				w := serve(JSONContentTypeGuard(h), r)

				if w.Code != http.StatusOK || !*called {
					t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
				}
			})
		}
	}
}

func TestJSONContentTypeGuard_RejectsOtherContentTypes(t *testing.T) {
	for _, contentType := range []string{
		"text/plain",
		"application/x-www-form-urlencoded",
		"multipart/form-data; boundary=abc",
		"application/json; charset",
		"application/jsonx",
		"application/merge-patch+json",
		`application/json; charset="utf-8`,
	} {
		t.Run(contentType, func(t *testing.T) {
			h, called := recordingHandler()
			r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
			r.Header.Set("Content-Type", contentType)
			w := serve(JSONContentTypeGuard(h), r)

			if w.Code != http.StatusUnsupportedMediaType || *called {
				t.Fatalf("código = %d, handler chamado = %v, want 415 e false", w.Code, *called)
			}
		})
	}
}

func TestJSONContentTypeGuard_SkipsRoutesOutsideTheList(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/logout"},
		{http.MethodPost, "/api/me/avatar"},
		{http.MethodPost, "/api/uploads"},
		{http.MethodPost, "/api/voice/webhook"},
		{http.MethodDelete, "/api/rooms/room-1"},
		{http.MethodDelete, "/api/rooms/room-1/messages/msg-1"},
		{http.MethodDelete, "/api/me/avatar"},
		{http.MethodDelete, "/api/uploads/img-1"},
		{http.MethodGet, "/api/me"},
		{http.MethodGet, "/api/rooms"},
		{http.MethodGet, "/api/rooms/room-1/messages"},
		{http.MethodGet, "/api/health"},
		{http.MethodPost, "/api/me"},
		{http.MethodPatch, "/api/register"},
		{http.MethodPost, "/api/rooms/room-1"},
		{http.MethodPatch, "/api/rooms/room-1/messages"},
		{http.MethodPatch, "/api/rooms/room-1/messages/msg-1/reactions"},
		{http.MethodGet, "/api/rooms/room-1/messages/msg-1/reactions"},
		{http.MethodDelete, "/api/voice/token"},
		{http.MethodPost, "/api/rooms/room-1/messages/msg-1"},
		{http.MethodPost, "/api/register/extra"},
		{http.MethodPost, "/api/register/"},
		{http.MethodPatch, "/api/rooms/room-1/"},
		{http.MethodPatch, "/api/rooms//messages/msg-1"},
		{http.MethodPatch, "/api/rooms//"},
		{http.MethodPost, "/api/ROOMS"},
		{http.MethodPost, "/API/login"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(JSONContentTypeGuard(h), httptest.NewRequest(tc.method, tc.path, nil))

			if w.Code != http.StatusOK || !*called {
				t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
			}
		})
	}
}

func TestJSONContentTypeGuard_EncodedSlashStaysInsideOneSegment(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPatch, "/api/rooms/room%2F1"},
		{http.MethodPatch, "/api/rooms/room%2F1/messages/msg-1"},
		{http.MethodPatch, "/api/rooms/room-1/messages/msg%2F1"},
		{http.MethodDelete, "/api/rooms/room%2F1/messages/msg%2F2/reactions"},
		{http.MethodPost, "/api/rooms/room%2F1/messages/msg-1/reactions"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(JSONContentTypeGuard(h), httptest.NewRequest(tc.method, tc.path, nil))

			if w.Code != http.StatusUnsupportedMediaType || *called {
				t.Fatalf("código = %d, handler chamado = %v, want 415 e false", w.Code, *called)
			}
		})
	}
}

func TestJSONContentTypeGuard_EncodedSlashDoesNotCreateRouteSegments(t *testing.T) {
	for _, path := range []string{"/api/rooms/room%2Fmessages/msg-1", "/api%2Flogin", "/api/register%2Fextra"} {
		t.Run(path, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(JSONContentTypeGuard(h), httptest.NewRequest(http.MethodPatch, path, nil))

			if w.Code != http.StatusOK || !*called {
				t.Fatalf("código = %d, handler chamado = %v, want 200 e true", w.Code, *called)
			}
		})
	}
}

func TestJSONContentTypeGuard_DecodesLiteralSegmentsBeforeMatching(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/regis%74er"},
		{http.MethodPatch, "/%61pi/me"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			h, called := recordingHandler()
			w := serve(JSONContentTypeGuard(h), httptest.NewRequest(tc.method, tc.path, nil))

			if w.Code != http.StatusUnsupportedMediaType || *called {
				t.Fatalf("código = %d, handler chamado = %v, want 415 e false", w.Code, *called)
			}
		})
	}
}
