package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
)

type profileRepositoryStub struct {
	called     bool
	params     UpdateProfileParams
	nameTaken  bool
	lookupName string
	lookupID   uuid.UUID
}

func (r *profileRepositoryStub) DisplayNameMatchesOtherUsername(_ context.Context, arg DisplayNameMatchesOtherUsernameParams) (bool, error) {
	r.lookupName = arg.DisplayName
	r.lookupID = arg.ID
	return r.nameTaken, nil
}

func (r *profileRepositoryStub) UpdateProfile(_ context.Context, params UpdateProfileParams) (UpdateProfileRow, error) {
	r.called = true
	r.params = params
	return UpdateProfileRow{DisplayName: params.DisplayName.String}, nil
}

func TestUpdateProfilePreservesOmittedFields(t *testing.T) {
	repo := &profileRepositoryStub{}
	name := "  Nome  "
	_, err := NewUpdateProfileService(repo).Execute(context.Background(), UpdateProfileInput{UserID: uuid.New(), DisplayName: &name})
	if err != nil || !repo.called || repo.params.DisplayName.String != "Nome" || repo.params.Bio.Valid || repo.params.StatusText.Valid {
		t.Fatalf("params=%+v err=%v", repo.params, err)
	}
}

func TestUpdateProfileRejectsLongName(t *testing.T) {
	repo := &profileRepositoryStub{}
	name := strings.Repeat("x", 33)
	_, err := NewUpdateProfileService(repo).Execute(context.Background(), UpdateProfileInput{UserID: uuid.New(), DisplayName: &name})
	if err == nil || repo.called {
		t.Fatalf("called=%v err=%v", repo.called, err)
	}
}

func TestUpdateProfileRejectsNameOfAnotherUser(t *testing.T) {
	repo := &profileRepositoryStub{nameTaken: true}
	userID := uuid.New()
	name := "  Ána "
	_, err := NewUpdateProfileService(repo).Execute(context.Background(), UpdateProfileInput{UserID: userID, DisplayName: &name})
	var httpErr *httpx.Error
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusUnprocessableEntity || httpErr.Code != DisplayNameTakenCode || repo.called {
		t.Fatalf("err=%v called=%v", err, repo.called)
	}
	if repo.lookupName != "Ána" || repo.lookupID != userID {
		t.Fatalf("lookup=%q id=%s", repo.lookupName, repo.lookupID)
	}
}

func TestUpdateProfileSkipsNameLookupWhenNameOmittedOrEmpty(t *testing.T) {
	repo := &profileRepositoryStub{nameTaken: true}
	bio := "oi"
	empty := "  "
	service := NewUpdateProfileService(repo)
	if _, err := service.Execute(context.Background(), UpdateProfileInput{UserID: uuid.New(), Bio: &bio}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(context.Background(), UpdateProfileInput{UserID: uuid.New(), DisplayName: &empty}); err != nil {
		t.Fatal(err)
	}
	if repo.lookupName != "" {
		t.Fatalf("lookup=%q", repo.lookupName)
	}
}
