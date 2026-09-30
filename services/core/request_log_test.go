package main

import (
	"testing"
)

func TestSanitizeRequestPathRedactsEnrollmentProfileToken(t *testing.T) {
	if got := sanitizeRequestPath("/api/mdm/profile/secret-enrollment-token"); got != "/api/mdm/profile/<redacted>" {
		t.Fatalf("sanitizeRequestPath leaked enrollment token: %q", got)
	}
}
