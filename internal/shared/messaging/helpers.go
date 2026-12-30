package messaging

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
)

const (
	DefaultMessagesLimit = 50
	MaxMessagesLimit     = 200
	MaxMessageLength     = 4000
	MaxEmojiRunes        = 10
	MaxDistinctEmojis    = 20
	MaxAttachments       = 10
	cursorSeparator      = "|"
)

var (
	ErrInvalidCursor     = errors.New("invalid cursor")
	ErrEmptyEmoji        = errors.New("empty emoji")
	ErrEmojiTooLong      = errors.New("emoji too long")
	ErrAttachmentInvalid = errors.New("invalid attachment")
)

type Cursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

func (c Cursor) Encode() string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + cursorSeparator + c.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeCursor(encoded string) (Cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Cursor{}, ErrInvalidCursor
	}
	parts := strings.Split(string(raw), cursorSeparator)
	if len(parts) != 2 {
		return Cursor{}, ErrInvalidCursor
	}
	createdAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return Cursor{}, ErrInvalidCursor
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return Cursor{}, ErrInvalidCursor
	}
	return Cursor{CreatedAt: createdAt, ID: id}, nil
}

func ClampMessagesLimit(limit int) int {
	if limit <= 0 {
		return DefaultMessagesLimit
	}
	return min(limit, MaxMessagesLimit)
}

func NormalizeEmoji(raw string) (string, error) {
	emoji := strings.TrimSpace(raw)
	if emoji == "" {
		return "", ErrEmptyEmoji
	}
	if utf8.RuneCountInString(emoji) > MaxEmojiRunes {
		return "", ErrEmojiTooLong
	}
	return emoji, nil
}

type AttachmentPayload struct {
	ID           uuid.UUID `json:"id"`
	ContentType  string    `json:"content_type"`
	SizeBytes    int64     `json:"size_bytes"`
	URL          string    `json:"url"`
	URLExpiresAt time.Time `json:"url_expires_at"`
}

type AttachmentSigner interface {
	PresignGet(context.Context, string, time.Duration) (storage.SignedURL, error)
}

func ValidateAttachmentIDs(ids []uuid.UUID) error {
	if len(ids) > MaxAttachments {
		return ErrAttachmentInvalid
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			return ErrAttachmentInvalid
		}
		seen[id] = true
	}
	return nil
}
