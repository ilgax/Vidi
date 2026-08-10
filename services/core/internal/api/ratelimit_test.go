package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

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
