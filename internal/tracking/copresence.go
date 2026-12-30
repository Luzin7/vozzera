package tracking

import (
	"bytes"
	"time"

	"github.com/google/uuid"
)

type DayOverlap struct {
	DayUTC  time.Time
	Seconds int32
}

func SplitByUTCDay(start, end time.Time) []DayOverlap {
	cur := start.UTC()
	limit := end.UTC()
	if !limit.After(cur) {
		return nil
	}

	var parts []DayOverlap
	for cur.Before(limit) {
		dayStart := time.Date(cur.Year(), cur.Month(), cur.Day(), 0, 0, 0, 0, time.UTC)
		nextDay := dayStart.AddDate(0, 0, 1)
		segEnd := limit
		if nextDay.Before(segEnd) {
			segEnd = nextDay
		}
		seconds := int32(segEnd.Sub(cur) / time.Second)
		if seconds > 0 {
			parts = append(parts, DayOverlap{DayUTC: dayStart, Seconds: seconds})
		}
		cur = segEnd
	}
	return parts
}

func CanonicalPair(a, b uuid.UUID) (uuid.UUID, uuid.UUID, bool) {
	cmp := bytes.Compare(a[:], b[:])
	if cmp == 0 {
		return uuid.Nil, uuid.Nil, false
	}
	if cmp < 0 {
		return a, b, true
	}
	return b, a, true
}
