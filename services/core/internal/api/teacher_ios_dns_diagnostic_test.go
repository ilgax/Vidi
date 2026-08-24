package api

import (
	"testing"
	"time"
)

func TestIOSDNSDiagnosticTokenRoundTrip(t *testing.T) {
	token, hash, err := newIOSDNSDiagnosticToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 64 {
		t.Fatalf("token length = %d, want 64", len(token))
	}
	if len(hash) != 64 {
		t.Fatalf("hash length = %d, want 64", len(hash))
	}
	if !iosDNSDiagnosticTokenMatches(token, hash) {
		t.Fatal("generated token must match stored hash")
	}
	if iosDNSDiagnosticTokenMatches(token+"x", hash) {
		t.Fatal("different token must not match")
	}
}

func TestIOSDNSDiagnosticStatusDoesNotExposeTokenHash(t *testing.T) {
	now := time.Now().UTC()
	expires := now.Add(iosDNSDiagnosticTTL)
	session := iosDNSDiagnosticSession{
		TokenHash:                    "secret-hash",
		StartedAt:                    now,
		ExpiresAt:                    expires,
		ClientCertificatePresent:     true,
		ClientCertificateVerify:      "SUCCESS",
		ClientCertificateFingerprint: "abc123",
	}
	status := iosDNSDiagnosticStatusFromSession(session, true)
	if !status.Active || status.Token != "" {
		t.Fatalf("status = %#v, expected active status without bearer token", status)
	}
	if status.StartedAt == nil || !status.StartedAt.Equal(now) {
		t.Fatal("started_at was not preserved")
	}
	if status.ExpiresAt == nil || !status.ExpiresAt.Equal(expires) {
		t.Fatal("expires_at was not preserved")
	}
	if !status.ClientCertificatePresent || status.ClientCertificateVerify != "SUCCESS" {
		t.Fatal("certificate observation was not preserved")
	}
}
