package profile

import (
	"fmt"

	"github.com/google/uuid"
)

func AvatarURL(id uuid.UUID, key string, version int32) string {
	if key == "" || version < 1 {
		return ""
	}
	return fmt.Sprintf("/api/users/%s/avatar?v=%d", id, version)
}
