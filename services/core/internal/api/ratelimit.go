package api

import (
	"net/http"
	"sync"
	"time"
)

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

// allow consumes one token for key, returning false when the bucket is empty.
func (l *rateLimiter) allow(key string) bool {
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

// prune removes buckets that have not been used for olderThan, so a
// firehose of distinct keys (e.g. spoofed IPs) cannot grow memory forever.
func (l *rateLimiter) prune(olderThan time.Duration) {
	if l == nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := time.Now().Add(-olderThan)
	for key, b := range l.buckets {
		if b.lastRefill.Before(cutoff) {
			delete(l.buckets, key)
		}
	}
}

// NewIPRateLimiter limits requests per source IP (uses normalized client IP).
func NewIPRateLimiter(rate, burst float64) *rateLimiter {
	return newRateLimiter(rate, burst)
}

// NewDeviceRateLimiter limits requests per device ID from X-Device-ID header.
func NewDeviceRateLimiter(rate, burst float64) *rateLimiter {
	return newRateLimiter(rate, burst)
}

// RateLimitIP returns middleware that limits by client IP.
func RateLimitIP(l *rateLimiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, clientIPKey)
}

// RateLimitDevice returns middleware that limits by X-Device-ID.
func RateLimitDevice(l *rateLimiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, deviceIDKey)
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

// rateLimitMiddleware wraps a handler with per-key rate limiting.
// It derives the key from request attributes (e.g. device ID or client IP)
// and responds 429 when the quota is exceeded.
func rateLimitMiddleware(l *rateLimiter, keyFn func(*http.Request) string) func(http.Handler) http.Handler {
	if l == nil || keyFn == nil {
		return func(next http.Handler) http.Handler { return next }
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := keyFn(r)
			if key != "" && !l.allow(key) {
				http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// startBucketPruner periodically evicts idle rate-limit keys.
func startBucketPruner(l *rateLimiter, interval, olderThan time.Duration, stop <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				l.prune(olderThan)
			case <-stop:
				return
			}
		}
	}()
}

// StartRateLimitPruning kicks off periodic pruning of idle limiter keys so
// spoofed-IP floods cannot grow the limiter map without bound.
func StartRateLimitPruning(l *rateLimiter, interval time.Duration, stop <-chan struct{}) {
	if l == nil {
		return
	}
	startBucketPruner(l, interval, 24*time.Hour*30, stop)
}
