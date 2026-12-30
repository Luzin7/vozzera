package chat

import (
	"github.com/Luzin7/vozzera-backend/internal/shared/messaging"
)

type messageCursor messaging.Cursor

func (c messageCursor) encode() string {
	return messaging.Cursor(c).Encode()
}

func decodeMessageCursor(encoded string) (messageCursor, error) {
	cursor, err := messaging.DecodeCursor(encoded)
	if err != nil {
		return messageCursor{}, ErrInvalidCursor
	}
	return messageCursor(cursor), nil
}
