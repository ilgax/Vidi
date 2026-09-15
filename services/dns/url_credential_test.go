package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
)

func TestURLCredentialAuthenticationAndRedaction(t *testing.T) {
	resetCredentialTestState(t)
	oldLimiter := dohPreAuthLimiter
	dohPreAuthLimiter = newTokenBucketLimiter(1000, 10000)
	t.Cleanup(func() { dohPreAuthLimiter = oldLimiter })
	id := "dcb2d0a0-1c09-40d8-a712-15fafaa9ca0c"
	secret := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{241}, 32))
	hash := sha256.Sum256([]byte(secret))
	old := lookupURLCredential
	logger := slog.Default()
	defer func() { lookupURLCredential = old; slog.SetDefault(logger) }()
	for _, tc := range []struct {
		name, path string
		active     bool
		hash       []byte
		err        error
		want       error
	}{
		{"valid", "/dns-query/" + id + "/" + secret, true, hash[:], nil, nil},
		{"wrong secret", "/dns-query/" + id + "/" + strings.Repeat("A", 43), true, hash[:], nil, errAuthInvalidToken},
		{"removed", "/dns-query/" + id + "/" + secret, false, hash[:], nil, errAuthDeviceRejected},
		{"unknown", "/dns-query/" + id + "/" + secret, false, nil, nil, errAuthDeviceRejected},
		{"no verifier", "/dns-query/" + id + "/" + secret, true, nil, nil, errAuthInvalidToken},
		{"backend", "/dns-query/" + id + "/" + secret, false, nil, errors.New("unavailable"), errAuthBackend},
		{"malformed", "/dns-query/" + id + "/" + secret + "/oops", true, hash[:], nil, errAuthInvalidToken},
		{"bad id", "/dns-query/not-a-device/" + secret, true, hash[:], nil, errAuthInvalidToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			urlCredentialState = newCredentialState()
			var logs bytes.Buffer
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			lookupURLCredential = func(_ context.Context, got string) ([]byte, bool, error) {
				if got != id {
					t.Fatal("wrong device lookup")
				}
				return tc.hash, tc.active, tc.err
			}
			r := httptest.NewRequest("POST", tc.path, nil)
			got, err := authenticateDoH(r)
			if !errors.Is(err, tc.want) {
				t.Fatalf("unexpected authentication outcome: %v", err)
			}
			if err == nil && got != id {
				t.Fatal("identity mismatch")
			}
			if strings.Contains(logs.String(), secret) {
				t.Fatal("credential leaked in logs")
			}
			if tc.want != nil {
				if strings.Contains(logs.String(), `"device_id":`) || !strings.Contains(logs.String(), `"claimed_device_id":`) {
					t.Fatal("unverified claim attributed as authenticated identity")
				}
				w := httptest.NewRecorder()
				handleDoH(w, httptest.NewRequest("GET", tc.path+"?dns=AAAA", nil))
				if strings.Contains(w.Body.String(), secret) {
					t.Fatal("credential leaked in error response")
				}
			}
		})
	}
}

func TestURLCredentialRevocationAfterCacheTTL(t *testing.T) {
	resetCredentialTestState(t)
	now := time.Now()
	urlCredentialState.now = func() time.Time { return now }
	oldLimiter := dohPreAuthLimiter
	dohPreAuthLimiter = newTokenBucketLimiter(1000, 10000)
	t.Cleanup(func() { dohPreAuthLimiter = oldLimiter })
	old := lookupURLCredential
	defer func() { lookupURLCredential = old }()
	secret := strings.Repeat("A", 43)
	hash := sha256.Sum256([]byte(secret))
	active := true
	lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { return hash[:], active, nil }
	request := func() error {
		_, err := authenticateDoH(httptest.NewRequest("GET", "/dns-query/dcb2d0a0-1c09-40d8-a712-15fafaa9ca0c/"+secret, nil))
		return err
	}
	if request() != nil {
		t.Fatal("initial auth failed")
	}
	active = false
	if request() != nil {
		t.Fatal("positive cache missing")
	}
	now = now.Add(credentialAuthTTL)
	if !errors.Is(request(), errAuthDeviceRejected) {
		t.Fatal("removed device still authenticated")
	}
}

func TestURLCredentialBypassesURLCapturingMiddlewareAndRedirects(t *testing.T) {
	oldLimiter := dohPreAuthLimiter
	dohPreAuthLimiter = newTokenBucketLimiter(1000, 10000)
	t.Cleanup(func() { dohPreAuthLimiter = oldLimiter })
	handler := credentialSafeHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("secret reached URL-capturing middleware") }))
	for _, path := range []string{"/dns-query/device/secret", "/dns-query//secret", "/dns-query/../secret", "/dns-query/device/secret/", "//dns-query/device/secret", "/ignored/../dns-query/device/secret"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if (w.Code != http.StatusUnauthorized && w.Code != http.StatusNotFound) || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "secret") {
			t.Fatalf("unsafe malformed-path response: %d", w.Code)
		}
	}
}

func TestURLCredentialGETPOSTProcessWithoutSecretCapture(t *testing.T) {
	resetCredentialTestState(t)
	old := lookupURLCredential
	oldLimiter := dohLimiter
	logger := slog.Default()
	defer func() { lookupURLCredential = old; dohLimiter = oldLimiter; slog.SetDefault(logger) }()
	dohLimiter = newTokenBucketLimiter(1000, 10000)
	secret := strings.Repeat("A", 43)
	hash := sha256.Sum256([]byte(secret))
	lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { return hash[:], true, nil }
	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, "use-application-dns.net.", dns.TypeA)
	if err := msg.Pack(); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "POST"} {
		path := "/dns-query/dcb2d0a0-1c09-40d8-a712-15fafaa9ca0c/" + secret
		if method == "GET" {
			path += "?dns=" + base64.RawURLEncoding.EncodeToString(msg.Data)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(msg.Data))
		r.Header.Set("Content-Type", "application/dns-message")
		urlCredentialState = newCredentialState()
		var logs bytes.Buffer
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		w := httptest.NewRecorder()
		credentialSafeHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("DoH reached Sentry boundary") })).ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/dns-message" {
			t.Fatalf("DoH failed: %d", w.Code)
		}
		if strings.Contains(logs.String(), secret) || strings.Contains(r.RequestURI, secret) {
			t.Fatal("credential captured")
		}
		if strings.Count(logs.String(), "\n") != 1 || !strings.Contains(logs.String(), "dns.authenticated") || !strings.Contains(logs.String(), `"device_id":`) {
			t.Fatal("expected one attributed authentication event")
		}
	}
}
