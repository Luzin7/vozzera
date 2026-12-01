package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
)

type attachmentTestRepo struct {
	*fakeRepo
	claimed int
	fail    bool
}

func (r *attachmentTestRepo) ClaimAttachment(_ context.Context, p ClaimAttachmentParams) (ClaimAttachmentRow, error) {
	r.claimed++
	if r.fail {
		return ClaimAttachmentRow{}, errors.New("unavailable")
	}
	return ClaimAttachmentRow{ID: p.ID, ObjectKey: "object", ContentType: "image/png", SizeBytes: 42}, nil
}
func (r *attachmentTestRepo) GetMessageAttachments(context.Context, []uuid.UUID) ([]GetMessageAttachmentsRow, error) {
	return nil, nil
}

type testSigner struct{}

func (testSigner) PresignGet(context.Context, string, time.Duration) (storage.SignedURL, error) {
	return storage.SignedURL{URL: "https://example.com", ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func TestClaimAttachments(t *testing.T) {
	id, owner, message := uuid.New(), uuid.New(), uuid.New()
	repo := &attachmentTestRepo{fakeRepo: newFakeRepo()}
	got, err := claimAttachments(context.Background(), repo, testSigner{}, time.Hour, message, owner, []uuid.UUID{id})
	if err != nil || len(got) != 1 || got[0].ID != id || repo.claimed != 1 {
		t.Fatalf("got=%v err=%v", got, err)
	}
	repo.fail = true
	_, err = claimAttachments(context.Background(), repo, testSigner{}, time.Hour, message, owner, []uuid.UUID{id})
	if !errors.Is(err, ErrAttachmentInvalid) {
		t.Fatalf("err=%v", err)
	}
}
func TestValidateAttachmentIDs(t *testing.T) {
	id := uuid.New()
	if err := validateAttachmentIDs([]uuid.UUID{id, id}); !errors.Is(err, ErrAttachmentInvalid) {
		t.Fatal(err)
	}
	if err := validateAttachmentIDs([]uuid.UUID{uuid.Nil}); !errors.Is(err, ErrAttachmentInvalid) {
		t.Fatal(err)
	}
	if err := validateAttachmentIDs([]uuid.UUID{id}); err != nil {
		t.Fatal(err)
	}
}
