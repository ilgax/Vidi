package api

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

// Limiter is a token-bucket rate limiter keyed by arbitrary strings.
type Limiter interface {
	// Allow consumes one token for key, reporting false when the bucket is
	// empty; a nil limiter always allows.
	Allow(key string) bool
	// Prune evicts idle buckets so spoofed-key floods cannot grow memory.
	Prune()
}

// tokenBucket is a simple in-memory token bucket for one key.
type tokenBucket struct {
	tokens     float64
	lastRefill time.Time
}

// rateLimiter maps keys to token buckets. Safe for concurrent use.
// Used to throttle per-device-ID and per-IP endpoints so a single
// compromised device token or spoofed address cannot flood upstream.
type rateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*tokenBucket

	rate  float64 // tokens added per second
	burst float64 // maximum bucket size (short burst allowance)
}

func newRateLimiter(rate, burst float64) *rateLimiter {
	return &rateLimiter{
		buckets: make(map[string]*tokenBucket),
		rate:    rate,
		burst:   burst,
	}
}

// Allow consumes one token for key, returning false when the bucket is empty.
func (l *rateLimiter) Allow(key string) bool {
	if l == nil {
		return true
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	b, ok := l.buckets[key]
	if !ok {
		b = &tokenBucket{tokens: l.burst, lastRefill: now}
		l.buckets[key] = b
	}

	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.lastRefill = now
	}

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Prune removes buckets that have not been used for 30 days, so a
// firehose of distinct keys (e.g. spoofed IPs) cannot grow memory forever.
func (l *rateLimiter) Prune() {
	if l == nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	for key, b := range l.buckets {
		if b.lastRefill.Before(cutoff) {
			delete(l.buckets, key)
		}
	}
}

// NewIPRateLimiter limits requests per source IP (uses normalized client IP).
func NewIPRateLimiter(rate, burst float64) Limiter {
	return newRateLimiter(rate, burst)
}

// NewDeviceRateLimiter limits requests per device ID from X-Device-ID header.
func NewDeviceRateLimiter(rate, burst float64) Limiter {
	return newRateLimiter(rate, burst)
}

// RateLimitIP returns middleware that limits by client IP.
func RateLimitIP(l Limiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, clientIPKey)
}

// RateLimitDevice returns middleware that limits by X-Device-ID.
func RateLimitDevice(l Limiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, deviceIDKey)
}

// RateLimitRepairToken limits the Web Clip page and repair API by the repair
// capability token. The page carries the token in its path while API calls
// carry it in X-Repair-Token; requests without either credential fall back to
// the normalized client IP instead of bypassing the limiter.
func RateLimitRepairToken(l Limiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, repairTokenKey)
}

// RateLimitNativeCredential limits iOS native-client API calls by a hash of the
// bearer capability. Invalid/missing credentials fall back to source IP so they
// cannot bypass the limiter by varying malformed headers.
func RateLimitNativeCredential(l Limiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, nativeCredentialRateLimitKey)
}

// WithRateLimit wraps a handler with the given rate-limit middleware so it
// can be passed directly as a chi route handler.
func WithRateLimit(mw func(http.Handler) http.Handler, h http.HandlerFunc) http.HandlerFunc {
	return mw(h).ServeHTTP
}

// clientIPKey returns a rate-limit key from the normalized client IP.
func clientIPKey(r *http.Request) string {
	return requestClientIP(r)
}

// deviceIDKey returns a rate-limit key from the X-Device-ID header.
func deviceIDKey(r *http.Request) string {
	return r.Header.Get("X-Device-ID")
}

func repairTokenKey(r *http.Request) string {
	token := strings.TrimSpace(r.Header.Get("X-Repair-Token"))
	if token == "" {
		const marker = "/fix-issue/"
		if i := strings.Index(r.URL.Path, marker); i >= 0 {
			rest := strings.TrimPrefix(r.URL.Path[i+len(marker):], "/")
			segment := rest
			if slash := strings.IndexByte(segment, '/'); slash >= 0 {
				segment = segment[:slash]
			}
			if segment != "" && segment != "api" {
				token = segment
			}
		}
	}
	if token == "" {
		return "repair-ip:" + clientIPKey(r)
	}
	return "repair-token:" + repairTokenHash(token)
}

// rateLimitMiddleware wraps a handler with per-key rate limiting.
// It derives the key from request attributes (e.g. device ID or client IP)
// and responds 429 when the quota is exceeded.
func rateLimitMiddleware(l Limiter, keyFn func(*http.Request) string) func(http.Handler) http.Handler {
	if l == nil || keyFn == nil {
		return func(next http.Handler) http.Handler { return next }
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := keyFn(r)
			if key != "" && !l.Allow(key) {
				http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// StartRateLimitPruning kicks off periodic pruning of idle limiter keys so
// spoofed-IP floods cannot grow the limiter map without bound. The limiter
// must be one created by NewIPRateLimiter or NewDeviceRateLimiter.
func StartRateLimitPruning(l Limiter, interval time.Duration, stop <-chan struct{}) {
	if l == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				l.Prune()
			case <-stop:
				return
			}
		}
	}()
}
