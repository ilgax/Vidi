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
	if testA != "https://panel.example.com/dns-diagnostic/"+token+"/dns-query" {
		t.Fatalf("Test A URL = %q", testA)
	}
	if strings.Contains(testA, ":4443") {
		t.Fatalf("Test A must use standard HTTPS: %q", testA)
	}

	oldMDMServerURL := mdmServerURL
	mdmServerURL = "https://mdm.example.com"
	t.Cleanup(func() { mdmServerURL = oldMDMServerURL })

	testB, err := diagnosticDoHURL(token, true)
	if err != nil {
		t.Fatal(err)
	}
	if testB != "https://mdm.example.com/dns-diagnostic/"+token+"/dns-query" {
		t.Fatalf("Test B URL = %q", testB)
	}
	if strings.Contains(testB, ":4443") {
		t.Fatalf("Test B must use standard HTTPS: %q", testB)
	}
}

func TestIOSDNSDiagnosticVariantsPreserveBaselineAndAddLifecycleExperiments(t *testing.T) {
	if iosDNSDiagnosticVariantA.WithIdentity || iosDNSDiagnosticVariantA.SystemScope || iosDNSDiagnosticVariantA.AlwaysConnect {
		t.Fatalf("Test A changed unexpectedly: %#v", iosDNSDiagnosticVariantA)
	}
	if !iosDNSDiagnosticVariantB.WithIdentity || iosDNSDiagnosticVariantB.SystemScope || iosDNSDiagnosticVariantB.AlwaysConnect {
		t.Fatalf("Test B changed unexpectedly: %#v", iosDNSDiagnosticVariantB)
	}
	if !iosDNSDiagnosticVariantC.WithIdentity || !iosDNSDiagnosticVariantC.SystemScope || iosDNSDiagnosticVariantC.AlwaysConnect {
		t.Fatalf("Test C must be Test B plus System scope only: %#v", iosDNSDiagnosticVariantC)
	}
	if !iosDNSDiagnosticVariantD.WithIdentity || !iosDNSDiagnosticVariantD.SystemScope || !iosDNSDiagnosticVariantD.AlwaysConnect {
		t.Fatalf("Test D must be Test C plus catch-all Connect: %#v", iosDNSDiagnosticVariantD)
	}
	if iosDNSDiagnosticVariantC.Filename != "vidi-dns-diagnostic-c.mobileconfig" || iosDNSDiagnosticVariantD.Filename != "vidi-dns-diagnostic-d.mobileconfig" {
		t.Fatalf("unexpected C/D filenames: %q %q", iosDNSDiagnosticVariantC.Filename, iosDNSDiagnosticVariantD.Filename)
	}
}

func TestDiagnosticDoHURLUsesConfiguredPanelOrigin(t *testing.T) {
	t.Setenv("FIX_ISSUE_PUBLIC_BASE", "https://school.example.org")
	got, err := diagnosticDoHURL("capability", false)
	if err != nil || got != "https://school.example.org/dns-diagnostic/capability/dns-query" {
		t.Fatalf("diagnostic URL=%q err=%v", got, err)
	}
	t.Setenv("FIX_ISSUE_PUBLIC_BASE", "http://school.example.org")
	if _, err = diagnosticDoHURL("capability", false); err == nil {
		t.Fatal("insecure diagnostic origin accepted")
	}
}
