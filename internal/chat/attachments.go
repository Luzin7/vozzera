package chat

import (
	"context"
	"errors"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/messaging"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

var ErrAttachmentInvalid = errors.New("anexo inválido ou indisponível")

type AttachmentPayload = messaging.AttachmentPayload
type AttachmentSigner = messaging.AttachmentSigner

func validateAttachmentIDs(ids []uuid.UUID) error {
	if err := messaging.ValidateAttachmentIDs(ids); err != nil {
		return ErrAttachmentInvalid
	}
	return nil
}
func claimAttachments(ctx context.Context, repo Repository, signer AttachmentSigner, ttl time.Duration, messageID, ownerID uuid.UUID, ids []uuid.UUID) ([]AttachmentPayload, error) {
	result := make([]AttachmentPayload, 0, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	attachmentRepo, ok := repo.(AttachmentRepository)
	if !ok || signer == nil {
		return nil, ErrAttachmentInvalid
	}
	for _, id := range ids {
		row, err := attachmentRepo.ClaimAttachment(ctx, ClaimAttachmentParams{MessageID: pgtype.UUID{Bytes: messageID, Valid: true}, ID: id, OwnerID: ownerID})
		if err != nil {
			return nil, ErrAttachmentInvalid
		}
		signed, err := signer.PresignGet(ctx, row.ObjectKey, ttl)
		if err != nil {
			return nil, err
		}
		result = append(result, AttachmentPayload{ID: row.ID, ContentType: row.ContentType, SizeBytes: row.SizeBytes, URL: signed.URL, URLExpiresAt: signed.ExpiresAt})
	}
	return result, nil
}
