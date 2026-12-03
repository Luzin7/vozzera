package auth

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
)

type profileNotifierSpy struct{ ids []uuid.UUID }

func (s *profileNotifierSpy) ProfileChanged(_ context.Context, id uuid.UUID) error {
	s.ids = append(s.ids, id)
	return nil
}

type avatarRepositoryStub struct {
	err    error
	oldKey string
}

func (r avatarRepositoryStub) SwapAvatar(context.Context, uuid.UUID, string) (string, int32, error) {
	return r.oldKey, 1, r.err
}

type noopAvatarStore struct{}

func (noopAvatarStore) Put(context.Context, string, string, io.Reader, int64) error { return nil }
func (noopAvatarStore) Delete(context.Context, string) error                        { return nil }

type allowAllLimiter struct{}

func (allowAllLimiter) Allow(context.Context, uuid.UUID) (bool, error) { return true, nil }

func authenticatedAs(userID uuid.UUID, next http.HandlerFunc) http.Handler {
	return httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
		return httpx.UserClaims{UserID: userID, SessionID: uuid.New()}, nil
	})(next)
}

func pngUpload(t *testing.T) (*bytes.Buffer, string) {
	t.Helper()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; filename="a.png"`)
	header.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(img.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body, writer.FormDataContentType()
}

func serveAvatar(t *testing.T, userID uuid.UUID, handler http.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "x"})
	w := httptest.NewRecorder()
	authenticatedAs(userID, handler).ServeHTTP(w, req)
	return w
}

func newAvatarHandlerFor(repoErr error, oldKey string, notifier ProfileNotifier) *AvatarHandler {
	service := NewAvatarService(avatarRepositoryStub{err: repoErr, oldKey: oldKey}, noopAvatarStore{})
	return NewAvatarHandler(service, nil, nil, allowAllLimiter{}, notifier)
}

func TestAvatarUploadPublishesProfileAfterSuccess(t *testing.T) {
	userID := uuid.New()
	spy := &profileNotifierSpy{}
	body, contentType := pngUpload(t)
	req := httptest.NewRequest(http.MethodPost, "/api/me/avatar", body)
	req.Header.Set("Content-Type", contentType)
	w := serveAvatar(t, userID, newAvatarHandlerFor(nil, "", spy).Upload, req)
	if w.Code != http.StatusOK || len(spy.ids) != 1 || spy.ids[0] != userID {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}

func TestAvatarUploadPublishesNothingWhenSwapFails(t *testing.T) {
	spy := &profileNotifierSpy{}
	body, contentType := pngUpload(t)
	req := httptest.NewRequest(http.MethodPost, "/api/me/avatar", body)
	req.Header.Set("Content-Type", contentType)
	w := serveAvatar(t, uuid.New(), newAvatarHandlerFor(errors.New("db"), "", spy).Upload, req)
	if w.Code != http.StatusInternalServerError || len(spy.ids) != 0 {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}

func TestAvatarRemovePublishesProfileAfterSuccess(t *testing.T) {
	userID := uuid.New()
	spy := &profileNotifierSpy{}
	req := httptest.NewRequest(http.MethodDelete, "/api/me/avatar", nil)
	w := serveAvatar(t, userID, newAvatarHandlerFor(nil, "avatars/old", spy).Remove, req)
	if w.Code != http.StatusNoContent || len(spy.ids) != 1 || spy.ids[0] != userID {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}

func TestAvatarRemovePublishesNothingWhenSwapFails(t *testing.T) {
	spy := &profileNotifierSpy{}
	req := httptest.NewRequest(http.MethodDelete, "/api/me/avatar", nil)
	w := serveAvatar(t, uuid.New(), newAvatarHandlerFor(errors.New("db"), "", spy).Remove, req)
	if w.Code != http.StatusInternalServerError || len(spy.ids) != 0 {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}

func patchMe(t *testing.T, repoErr error, changed bool, spy *profileNotifierSpy) (*httptest.ResponseRecorder, uuid.UUID) {
	t.Helper()
	userID := uuid.New()
	repo := newFakeRepo()
	repo.updateProfile = func(context.Context, UpdateProfileParams) (UpdateProfileRow, error) {
		return UpdateProfileRow{Changed: changed}, repoErr
	}
	mux := http.NewServeMux()
	RegisterHandlers(mux, AuthDeps{
		Repo:            repo,
		SessionTTL:      time.Hour,
		Revoker:         &revokeRecorder{},
		UserObserver:    &userObserverRecorder{},
		ProfileNotifier: spy,
		AuthMW: httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
			return httpx.UserClaims{UserID: userID, SessionID: uuid.New()}, nil
		}),
	})
	req := httptest.NewRequest(http.MethodPatch, "/api/me", strings.NewReader(`{"bio":"nova bio"}`))
	req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "x"})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w, userID
}

func TestPatchMePublishesProfileAfterSuccess(t *testing.T) {
	spy := &profileNotifierSpy{}
	w, userID := patchMe(t, nil, true, spy)
	if w.Code != http.StatusOK || len(spy.ids) != 1 || spy.ids[0] != userID {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}

func TestPatchMePublishesNothingWhenUpdateFails(t *testing.T) {
	spy := &profileNotifierSpy{}
	w, _ := patchMe(t, errors.New("db"), false, spy)
	if w.Code == http.StatusOK || len(spy.ids) != 0 {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}

func TestPatchMePublishesNothingWhenValuesUnchanged(t *testing.T) {
	spy := &profileNotifierSpy{}
	w, _ := patchMe(t, nil, false, spy)
	if w.Code != http.StatusOK || len(spy.ids) != 0 {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}

func TestAvatarRemovePublishesNothingWhenAlreadyEmpty(t *testing.T) {
	spy := &profileNotifierSpy{}
	req := httptest.NewRequest(http.MethodDelete, "/api/me/avatar", nil)
	w := serveAvatar(t, uuid.New(), newAvatarHandlerFor(nil, "", spy).Remove, req)
	if w.Code != http.StatusNoContent || len(spy.ids) != 0 {
		t.Fatalf("status=%d published=%v", w.Code, spy.ids)
	}
}
