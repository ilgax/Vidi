package api

import (
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"core/internal/security"
)

const (
	defaultLimiterMaxBuckets = 8192
	limiterIdleTTL           = 10 * time.Minute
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

	rate       float64 // tokens added per second
	burst      float64 // maximum bucket size (short burst allowance)
	maxBuckets int
}

func newRateLimiter(rate, burst float64) *rateLimiter {
	return &rateLimiter{
		buckets:    make(map[string]*tokenBucket),
		rate:       rate,
		burst:      burst,
		maxBuckets: defaultLimiterMaxBuckets,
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
		l.evictOldestIfFull()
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
	// Treat every request as activity for idle eviction, including requests
	// that arrive before a refill interval has elapsed.
	b.lastRefill = now

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Prune removes buckets that have not been used for the idle TTL, so a
// firehose of distinct keys (e.g. spoofed IPs) cannot grow memory forever.
func (l *rateLimiter) Prune() {
	if l == nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := time.Now().Add(-limiterIdleTTL)
	for key, b := range l.buckets {
		if b.lastRefill.Before(cutoff) {
			delete(l.buckets, key)
		}
	}
}

// evictOldestIfFull gives every limiter a hard memory ceiling even when the
// periodic pruning goroutine has not run yet. The oldest bucket is evicted
// deterministically so attacker-controlled keys cannot grow this map without
// bound during a sustained flood.
func (l *rateLimiter) evictOldestIfFull() {
	if l.maxBuckets <= 0 || len(l.buckets) < l.maxBuckets {
		return
	}
	var oldestKey string
	var oldest time.Time
	for key, bucket := range l.buckets {
		if oldestKey == "" || bucket.lastRefill.Before(oldest) ||
			(bucket.lastRefill.Equal(oldest) && key < oldestKey) {
			oldestKey = key
			oldest = bucket.lastRefill
		}
	}
	if oldestKey != "" {
		delete(l.buckets, oldestKey)
	}
}

// NewIPRateLimiter limits requests per source IP (uses normalized client IP).
func NewIPRateLimiter(rate, burst float64) Limiter {
	return newRateLimiter(rate, burst)
}

// NewDeviceRateLimiter limits signed device requests. Valid signed tokens are
// keyed by their canonical UUID; invalid or missing credentials fall back to
// the normalized source IP and therefore cannot allocate one bucket per
// attacker-controlled header value before endpoint authentication.
func NewDeviceRateLimiter(rate, burst float64) Limiter {
	return newRateLimiter(rate, burst)
}

// RateLimitIP returns middleware that limits by client IP.
func RateLimitIP(l Limiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, clientIPKey)
}

// RateLimitDevice returns middleware that uses a verified device UUID when the
// request carries a valid signed device token, otherwise the source IP.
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

// deviceIDKey authenticates the signed credential before allowing it to become
// a persistent limiter identity. This is deliberately a best-effort pre-auth
// check: the endpoint still performs its authoritative authentication.
func deviceIDKey(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("X-Device-ID"))
	if raw != "" {
		if deviceID, err := security.VerifyDeviceToken(raw, jwtSecret(), strings.TrimSpace(os.Getenv("SECRET_KEY_K1"))); err == nil {
			return "device:" + deviceID.String()
		}
	}
	return "device-ip:" + clientIPKey(r)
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
