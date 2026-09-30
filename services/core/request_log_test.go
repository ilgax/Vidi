package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5/middleware"
)

func TestVidiRequestLoggerRedactsFixIssueCapabilityPathAndQuery(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	handler := middleware.RequestID(vidiRequestLogger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	req := httptest.NewRequest(http.MethodGet, "/fix-issue/super-secret-capability?token=super-secret-capability", nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	output := logs.String()
	if strings.Contains(output, "super-secret-capability") {
		t.Fatalf("request log leaked capability token: %s", output)
	}
	if !strings.Contains(output, "path=/fix-issue/<redacted>") {
		t.Fatalf("request log did not identify the redacted Fix Issue path: %s", output)
	}
	if !strings.Contains(output, "request_id=") {
		t.Fatalf("request log omitted request ID: %s", output)
	}
}

func TestSanitizeRequestPathPreservesNonCapabilityFixIssueRoutes(t *testing.T) {
	for _, path := range []string{
		"/fix-issue/api/jobs",
		"/fix-issue/api/jobs/123",
		"/fix-issue/static/app.js",
	} {
		if got := sanitizeRequestPath(path); got != path {
			t.Errorf("sanitizeRequestPath(%q) = %q", path, got)
		}
	}
}

func TestSanitizeRequestPathRedactsEnrollmentProfileToken(t *testing.T) {
	if got := sanitizeRequestPath("/api/mdm/profile/secret-enrollment-token"); got != "/api/mdm/profile/<redacted>" {
		t.Fatalf("sanitizeRequestPath leaked enrollment token: %q", got)
	}
}
