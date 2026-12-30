package httpx

import "net/http"

func EdgeMiddleware(next http.Handler, corsOrigins []string, limiter *RateLimiter) http.Handler {
	guarded := CrossSiteGuard(limiter.Middleware(JSONContentTypeGuard(next)), corsOrigins)
	return SecurityHeaders(CORS(corsOrigins)(guarded))
}
