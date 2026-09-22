package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func serveCORS(origin, method string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/teacher/devices", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	CORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rec, req)
	return rec
}

func TestCORSAllowsBothApprovedFrontendOrigins(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "https://vidi.example.com,https://panel.example.com")

	for _, origin := range []string{"https://vidi.example.com", "https://panel.example.com"} {
		rec := serveCORS(origin, http.MethodGet, nil)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
			t.Fatalf("origin %q: Access-Control-Allow-Origin = %q", origin, got)
		}
	}
}

func TestCORSPreflightAllowsApprovedOriginHeaders(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "https://vidi.example.com,https://panel.example.com")

	rec := serveCORS("https://panel.example.com", http.MethodOptions, map[string]string{
		"Access-Control-Request-Method":  "PATCH",
		"Access-Control-Request-Headers": "Authorization, X-Impersonate, Idempotency-Key",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://panel.example.com" {
		t.Fatalf("preflight allow origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "Authorization, X-Impersonate, Idempotency-Key" {
		t.Fatalf("preflight allow headers = %q", got)
	}
}

func TestCORSRejectsUnknownOriginWithoutWildcard(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "https://vidi.example.com,https://panel.example.com")

	rec := serveCORS("https://untrusted.example", http.MethodGet, nil)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unknown origin received Access-Control-Allow-Origin = %q", got)
	}

	preflight := serveCORS("https://untrusted.example", http.MethodOptions, map[string]string{
		"Access-Control-Request-Method": "GET",
	})
	if preflight.Code != http.StatusForbidden {
		t.Fatalf("unknown preflight status = %d, want %d", preflight.Code, http.StatusForbidden)
	}
	if got := preflight.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unknown preflight received Access-Control-Allow-Origin = %q", got)
	}
}

func TestCORSWildcardConfigurationNeverMatches(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "*")

	rec := serveCORS("https://vidi.example.com", http.MethodGet, nil)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("wildcard configuration allowed an origin: %q", got)
	}
}

func TestCORSIgnoresRequestsWithoutOrigin(t *testing.T) {
	t.Setenv("CORS_ORIGINS", "")

	rec := serveCORS("", http.MethodGet, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("non-browser request status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("non-browser request received CORS header %q", got)
	}
}
