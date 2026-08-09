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
