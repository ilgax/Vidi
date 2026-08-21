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

func TestRateLimitRepairTokenUsesHeaderCredential(t *testing.T) {
	limiter := newRateLimiter(0, 1)
	handler := RateLimitRepairToken(limiter)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	first := httptest.NewRequest(http.MethodPost, "/fix-issue/api/jobs", nil)
	first.Header.Set("X-Repair-Token", "token-a")
	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, first)
	if firstResponse.Code != http.StatusNoContent {
		t.Fatalf("first request got %d", firstResponse.Code)
	}

	second := httptest.NewRequest(http.MethodPost, "/fix-issue/api/jobs", nil)
	second.Header.Set("X-Repair-Token", "token-a")
	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, second)
	if secondResponse.Code != http.StatusTooManyRequests {
		t.Fatalf("repeated token request got %d", secondResponse.Code)
	}
}

func TestRateLimitRepairTokenUsesPagePathCredential(t *testing.T) {
	limiter := newRateLimiter(0, 1)
	handler := RateLimitRepairToken(limiter)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	first := httptest.NewRequest(http.MethodGet, "/fix-issue/token-b", nil)
	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, first)
	if firstResponse.Code != http.StatusNoContent {
		t.Fatalf("first page request got %d", firstResponse.Code)
	}

	second := httptest.NewRequest(http.MethodGet, "/fix-issue/token-b", nil)
	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, second)
	if secondResponse.Code != http.StatusTooManyRequests {
		t.Fatalf("repeated page request got %d", secondResponse.Code)
	}
}

func TestRateLimitRepairTokenUsesIndependentCredentialBuckets(t *testing.T) {
	limiter := newRateLimiter(0, 1)
	handler := RateLimitRepairToken(limiter)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for _, token := range []string{"token-a", "token-b"} {
		req := httptest.NewRequest(http.MethodPost, "/fix-issue/api/jobs", nil)
		req.Header.Set("X-Repair-Token", token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusNoContent {
			t.Fatalf("first request for %s got %d", token, response.Code)
		}
	}

	repeated := httptest.NewRequest(http.MethodPost, "/fix-issue/api/jobs", nil)
	repeated.Header.Set("X-Repair-Token", "token-a")
	repeatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(repeatedResponse, repeated)
	if repeatedResponse.Code != http.StatusTooManyRequests {
		t.Fatalf("repeated token-a request got %d", repeatedResponse.Code)
	}
}

func TestRateLimitRepairTokenFallsBackToClientIPWithoutCredential(t *testing.T) {
	limiter := newRateLimiter(0, 1)
	handler := RateLimitRepairToken(limiter)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	first := httptest.NewRequest(http.MethodPost, "/fix-issue/api/jobs", nil)
	first.RemoteAddr = "192.0.2.10:1234"
	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, first)
	if firstResponse.Code != http.StatusNoContent {
		t.Fatalf("credential-free first request got %d", firstResponse.Code)
	}

	second := httptest.NewRequest(http.MethodPost, "/fix-issue/api/jobs", nil)
	second.RemoteAddr = "192.0.2.10:5678"
	second.Header.Set("X-Repair-Token", "   ")
	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, second)
	if secondResponse.Code != http.StatusTooManyRequests {
		t.Fatalf("credential-free repeated request got %d", secondResponse.Code)
	}
}
