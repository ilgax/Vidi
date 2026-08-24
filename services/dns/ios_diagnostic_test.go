package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
)

func TestIOSDNSDiagnosticTokenFromPath(t *testing.T) {
	token := strings.Repeat("a", 32)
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

func TestIOSDNSDiagnosticAuthorizationFailsClosed(t *testing.T) {
	t.Setenv(iosDNSDiagnosticTokenEnv, "")
	if iosDNSDiagnosticAuthorized("/dns-diagnostic/anything/dns-query") {
		t.Fatal("diagnostic must be disabled when token is unset")
	}

	short := "too-short"
	t.Setenv(iosDNSDiagnosticTokenEnv, short)
	if iosDNSDiagnosticAuthorized("/dns-diagnostic/" + short + "/dns-query") {
		t.Fatal("diagnostic must reject short configured tokens")
	}

	token := strings.Repeat("b", 32)
	t.Setenv(iosDNSDiagnosticTokenEnv, token)
	if !iosDNSDiagnosticAuthorized("/dns-diagnostic/" + token + "/dns-query") {
		t.Fatal("expected matching diagnostic token to authorize")
	}
	if iosDNSDiagnosticAuthorized("/dns-diagnostic/" + strings.Repeat("c", 32) + "/dns-query") {
		t.Fatal("unexpectedly authorized a different token")
	}
}

func TestIOSDNSDiagnosticCertificateState(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	verify, present, fingerprint := iosDNSDiagnosticCertificateState(req)
	if verify != "NONE" || present || fingerprint != "" {
		t.Fatalf("empty certificate state = (%q, %t, %q)", verify, present, fingerprint)
	}

	req.Header.Set("X-Vidi-Client-Verify", "FAILED:self-signed certificate")
	req.Header.Set("X-Vidi-Client-Cert", "present")
	req.Header.Set("X-Vidi-Client-Fingerprint", "abc123")
	verify, present, fingerprint = iosDNSDiagnosticCertificateState(req)
	if verify != "FAILED:self-signed certificate" || !present || fingerprint != "abc123" {
		t.Fatalf("certificate state = (%q, %t, %q)", verify, present, fingerprint)
	}
}

func TestIOSDNSDiagnosticHandlerForwardsWithoutDeviceAuthentication(t *testing.T) {
	token := strings.Repeat("d", 32)
	t.Setenv(iosDNSDiagnosticTokenEnv, token)

	oldForward := iosDNSDiagnosticForward
	oldLimiter := iosDNSDiagnosticLimiter
	iosDNSDiagnosticLimiter = newTokenBucketLimiter(1000, 1000)
	iosDNSDiagnosticForward = func(query *dns.Msg) (*dns.Msg, error) {
		reply := new(dns.Msg)
		dnsutil.SetReply(reply, query)
		return reply, nil
	}
	defer func() {
		iosDNSDiagnosticForward = oldForward
		iosDNSDiagnosticLimiter = oldLimiter
	}()

	body := packedDNSQuery(t)
	req := httptest.NewRequest(
		http.MethodPost,
		"/dns-diagnostic/"+token+"/dns-query",
		strings.NewReader(string(body)),
	)
	req.Header.Set("Content-Type", "application/dns-message")
	rec := httptest.NewRecorder()

	handleIOSDNSDiagnostic(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/dns-message" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
}

func TestIOSDNSDiagnosticHandlerHidesWrongToken(t *testing.T) {
	token := strings.Repeat("e", 32)
	t.Setenv(iosDNSDiagnosticTokenEnv, token)
	req := httptest.NewRequest(
		http.MethodPost,
		"/dns-diagnostic/"+strings.Repeat("f", 32)+"/dns-query",
		strings.NewReader(string(packedDNSQuery(t))),
	)
	req.Header.Set("Content-Type", "application/dns-message")
	rec := httptest.NewRecorder()

	handleIOSDNSDiagnostic(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
