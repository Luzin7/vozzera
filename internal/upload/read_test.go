package upload

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
)

type readStub struct {
	row     GetMessageAttachmentRow
	allowed bool
	signed  int
}

func (s *readStub) GetMessageAttachment(context.Context, uuid.UUID) (GetMessageAttachmentRow, error) {
	return s.row, nil
}
func (s *readStub) CanAccess(context.Context, uuid.UUID, httpx.UserClaims) (bool, error) {
	return s.allowed, nil
}
func (s *readStub) PresignGet(context.Context, string, time.Duration) (storage.SignedURL, error) {
	s.signed++
	return storage.SignedURL{URL: "https://example.com/image", ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func TestImageReadChecksRoom(t *testing.T) {
	stub := &readStub{row: GetMessageAttachmentRow{RoomID: uuid.New(), ObjectKey: "private"}}
	handler := httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
		return httpx.UserClaims{UserID: uuid.New()}, nil
	})(NewReadHandler(stub, stub, stub, time.Hour))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.SetPathValue("id", uuid.NewString())
	request.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "test"})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || stub.signed != 0 {
		t.Fatalf("status=%d signed=%d", response.Code, stub.signed)
	}
	stub.allowed = true
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || stub.signed != 1 {
		t.Fatalf("status=%d signed=%d", response.Code, stub.signed)
	}
}
