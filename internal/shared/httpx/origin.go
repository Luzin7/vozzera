package httpx

import "strings"

type originAllowlist map[string]struct{}

func newOriginAllowlist(allowedOrigins []string) originAllowlist {
	allowlist := make(originAllowlist, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		normalized := normalizeOrigin(origin)
		if normalized == "" {
			continue
		}
		allowlist[normalized] = struct{}{}
	}
	return allowlist
}

func (a originAllowlist) allows(origin string) bool {
	normalized := normalizeOrigin(origin)
	if normalized == "" {
		return false
	}
	_, ok := a[normalized]
	return ok
}

func normalizeOrigin(origin string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(origin)), "/")
}
