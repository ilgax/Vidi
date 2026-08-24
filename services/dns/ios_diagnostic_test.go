package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIOSDNSDiagnosticTokenFromPath(t *testing.T) {
	token := strings.Repeat("a", 64)
	path := "/dns-diagnostic/" + token + "/dns-query"
	got, ok := iosDNSDiagnosticTokenFromPath(path)
	if !ok || got != token {
		t.Fatalf("token parse = (%q, %t), want (%q, true)", got, ok, token)
	}
	for _, invalid := range []string{
		"/dns-diagnostic/",
		"/dns-diagnostic/abc",
		"/dns-diagnostic/a/b/dns-query",
		"/other/" + token + "/dns-query",
	} {
		if _, ok := iosDNSDiagnosticTokenFromPath(invalid); ok {
			t.Fatalf("unexpectedly accepted path %q", invalid)
		}
	}
}

func TestIOSDNSDiagnosticTokenMatchesHash(t *testing.T) {
	token := strings.Repeat("b", 64)
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	if !iosDNSDiagnosticTokenMatches(token, hash) {
		t.Fatal("expected matching token hash to authorize")
	}
	if iosDNSDiagnosticTokenMatches(strings.Repeat("c", 64), hash) {
		t.Fatal("different token must not authorize")
	}
	if iosDNSDiagnosticTokenMatches("", hash) || iosDNSDiagnosticTokenMatches(token, "") {
		t.Fatal("blank token/hash must fail closed")
	}
}

func TestIOSDNSDiagnosticCertificateState(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	verify, present, fingerprint := iosDNSDiagnosticCertificateState(req)
	if verify != "NONE" || present || fingerprint != "" {
		t.Fatalf("empty certificate state = (%q, %t, %q)", verify, present, fingerprint)
	}

	req.Header.Set("X-Vidi-Client-Verify", "SUCCESS")
	req.Header.Set("X-Vidi-Client-Cert", "present")
	req.Header.Set("X-Vidi-Client-Fingerprint", "abc123")
	verify, present, fingerprint = iosDNSDiagnosticCertificateState(req)
	if verify != "SUCCESS" || !present || fingerprint != "abc123" {
		t.Fatalf("certificate state = (%q, %t, %q)", verify, present, fingerprint)
	}
}
