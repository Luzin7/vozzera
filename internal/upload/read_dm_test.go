package upload

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type dmReadStub struct {
	dmRow   GetDMMessageAttachmentRow
	dmErr   error
	allowed bool
	gotUser uuid.UUID
	gotConv uuid.UUID
	signed  int
}

func (s *dmReadStub) GetMessageAttachment(context.Context, uuid.UUID) (GetMessageAttachmentRow, error) {
	return GetMessageAttachmentRow{}, pgx.ErrNoRows
}
func (s *dmReadStub) GetDMMessageAttachment(context.Context, uuid.UUID) (GetDMMessageAttachmentRow, error) {
	return s.dmRow, s.dmErr
}
func (s *dmReadStub) CanAccess(_ context.Context, convID, userID uuid.UUID) (bool, error) {
	s.gotConv = convID
	s.gotUser = userID
	return s.allowed, nil
}
func (s *dmReadStub) PresignGet(context.Context, string, time.Duration) (storage.SignedURL, error) {
	s.signed++
	return storage.SignedURL{URL: "https://example.com/dm-image", ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func TestImageRead_DMAttachmentNoModOverride(t *testing.T) {
	convID := uuid.New()
	adminID := uuid.New()
	participantID := uuid.New()
	stub := &dmReadStub{dmRow: GetDMMessageAttachmentRow{DmConversationID: convID, ObjectKey: "u/dm/pic.png"}}

	h := NewReadHandler(stub, nil, stub, time.Hour)
	h.ConfigureDMs(stub, stub)

	serveFor := func(claims httpx.UserClaims) *httptest.ResponseRecorder {
		mw := httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) { return claims, nil })
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.SetPathValue("id", uuid.NewString())
		req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "tok"})
		rec := httptest.NewRecorder()
		mw(h).ServeHTTP(rec, req)
		return rec
	}

	stub.allowed = false
	rec := serveFor(httpx.UserClaims{UserID: adminID, Role: httpx.RoleAdmin})
	if rec.Code != http.StatusNotFound || stub.signed != 0 {
		t.Fatalf("admin got status=%d signed=%d, want 404 and 0", rec.Code, stub.signed)
	}
	if stub.gotConv != convID || stub.gotUser != adminID {
		t.Errorf("CanAccess called with (%s, %s), want (%s, %s)", stub.gotConv, stub.gotUser, convID, adminID)
	}

	stub.allowed = true
	rec = serveFor(httpx.UserClaims{UserID: participantID, Role: httpx.RoleUser})
	if rec.Code != http.StatusOK || stub.signed != 1 {
		t.Fatalf("participant got status=%d signed=%d, want 200 and 1", rec.Code, stub.signed)
	}
}

func TestLockExpired_ProtectsLiveDMAttachments(t *testing.T) {
	for _, needle := range []string{"dm_message_id IS NULL", "dm_messages", "dm.deleted_at IS NOT NULL"} {
		if !strings.Contains(lockExpired, needle) {
			t.Errorf("lockExpired SQL missing %q: %s", needle, lockExpired)
		}
	}
	for _, needle := range []string{"dm_message_id IS NULL"} {
		if !strings.Contains(lockUnattached, needle) || !strings.Contains(deleteUnattached, needle) {
			t.Errorf("unattached SQL missing %q", needle)
		}
	}
}
