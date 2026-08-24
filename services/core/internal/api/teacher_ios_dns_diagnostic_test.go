package api

import (
	"strings"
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

func TestIOSDNSDiagnosticUsesStandardHTTPSHosts(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	testA, err := diagnosticDoHURL(token, false)
	if err != nil {
		t.Fatal(err)
	}
	if testA != "https://panel.umitylmz.com/dns-diagnostic/"+token+"/dns-query" {
		t.Fatalf("Test A URL = %q", testA)
	}
	if strings.Contains(testA, ":4443") {
		t.Fatalf("Test A must use standard HTTPS: %q", testA)
	}

	oldMDMServerURL := mdmServerURL
	mdmServerURL = "https://mdm.umitylmz.com"
	t.Cleanup(func() { mdmServerURL = oldMDMServerURL })

	testB, err := diagnosticDoHURL(token, true)
	if err != nil {
		t.Fatal(err)
	}
	if testB != "https://mdm.umitylmz.com/dns-diagnostic/"+token+"/dns-query" {
		t.Fatalf("Test B URL = %q", testB)
	}
	if strings.Contains(testB, ":4443") {
		t.Fatalf("Test B must use standard HTTPS: %q", testB)
	}
}
