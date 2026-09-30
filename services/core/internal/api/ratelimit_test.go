package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRateLimitDeviceDoesNotUseUnverifiedHeaderAsIdentity(t *testing.T) {
	t.Setenv("SECRET_KEY", "rate-limit-test-secret")
	limiter := newRateLimiter(0, 1)
	handler := RateLimitDevice(limiter)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for i := 0; i < 20000; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/device/checkin", nil)
		req.RemoteAddr = "192.0.2.20:1234"
		req.Header.Set("X-Device-ID", fmt.Sprintf("invalid-attacker-value-%d", i))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
	}
	if got := len(limiter.buckets); got != 1 {
		t.Fatalf("unverified device header buckets = %d, want one source-IP bucket", got)
	}
}

func TestRateLimiterHasHardBucketCeiling(t *testing.T) {
	limiter := newRateLimiter(0, 1)
	limiter.maxBuckets = 4
	for i := 0; i < 100; i++ {
		limiter.Allow(fmt.Sprintf("attacker-key-%d", i))
	}
	if got := len(limiter.buckets); got > limiter.maxBuckets {
		t.Fatalf("limiter buckets = %d, want <= %d", got, limiter.maxBuckets)
	}
}
