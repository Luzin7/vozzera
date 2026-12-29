package timezone

import (
	"errors"
	"strings"
	"time"
)

const (
	DefaultTimezone = "UTC"
	MaxTimezoneLen  = 64
)

var ErrInvalidTimezone = errors.New("fuso horário inválido")

func Validate(raw string) (string, error) {
	tz := strings.TrimSpace(raw)
	if tz == "" || len(tz) > MaxTimezoneLen || strings.EqualFold(tz, "Local") {
		return "", ErrInvalidTimezone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "", ErrInvalidTimezone
	}
	return tz, nil
}
