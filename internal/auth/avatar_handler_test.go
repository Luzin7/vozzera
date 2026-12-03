package auth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"
)

type avatarReadStub struct {
	called bool
}

func (s *avatarReadStub) Get(_ context.Context, _ string) (io.ReadCloser, string, error) {
	s.called = true
	return io.NopCloser(strings.NewReader("image")), "image/png", nil
}

type avatarLookupStub struct {
	key     string
	version int32
}

func (s avatarLookupStub) GetUserAvatar(context.Context, uuid.UUID) (GetUserAvatarRow, error) {
	return GetUserAvatarRow{AvatarKey: s.key, AvatarVersion: s.version}, nil
}

func TestAvatarReadRequiresCurrentVersion(t *testing.T) {
	reader := &avatarReadStub{}
	h := NewAvatarHandler(nil, reader, avatarLookupStub{key: "key", version: 2}, nil, nil)
	request := httptest.NewRequest(http.MethodGet, "/api/users/"+uuid.NewString()+"/avatar?v=1", nil)
	request.SetPathValue("id", uuid.NewString())
	w := httptest.NewRecorder()
	h.Read(w, request)
	if w.Code != http.StatusNotFound || reader.called {
		t.Fatalf("status=%d called=%v", w.Code, reader.called)
	}
}

func TestAvatarReadReturnsImmutableCache(t *testing.T) {
	reader := &avatarReadStub{}
	h := NewAvatarHandler(nil, reader, avatarLookupStub{key: "key", version: 2}, nil, nil)
	request := httptest.NewRequest(http.MethodGet, "/api/users/"+uuid.NewString()+"/avatar?v=2", nil)
	request.SetPathValue("id", uuid.NewString())
	w := httptest.NewRecorder()
	h.Read(w, request)
	if w.Code != http.StatusOK || w.Body.String() != "image" || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || w.Header().Get("Content-Length") != "5" {
		t.Fatalf("status=%d body=%q cache=%q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
	}
}

type truncatedAvatarReader struct{}

func (truncatedAvatarReader) Get(context.Context, string) (io.ReadCloser, string, error) {
	return io.NopCloser(io.MultiReader(strings.NewReader("im"), iotest.ErrReader(io.ErrUnexpectedEOF))), "image/png", nil
}

func TestAvatarReadTruncatedBodyReturns503WithoutCache(t *testing.T) {
	h := NewAvatarHandler(nil, truncatedAvatarReader{}, avatarLookupStub{key: "key", version: 2}, nil, nil)
	request := httptest.NewRequest(http.MethodGet, "/api/users/"+uuid.NewString()+"/avatar?v=2", nil)
	request.SetPathValue("id", uuid.NewString())
	w := httptest.NewRecorder()
	h.Read(w, request)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Cache-Control") != "" || strings.Contains(w.Body.String(), "im\n") {
		t.Fatalf("status=%d cache=%q body=%q", w.Code, w.Header().Get("Cache-Control"), w.Body.String())
	}
}
