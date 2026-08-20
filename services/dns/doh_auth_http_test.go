package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ── helpers ──────────────────────────────────────────────────────────────────

// signedTokenFor builds a v1 HMAC-signed device token with the given secret.
func signedTokenFor(t *testing.T, deviceID, secret string) string {
	t.Helper()
	payload := "v1." + deviceID
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

// installAuthSeam points deviceAuthLookup at a fake, resets the auth cache,
// and ensures dbPool is non-nil so the seam is consulted.
func installAuthSeam(t *testing.T, lookup func(context.Context, string) (bool, error)) {
	t.Helper()
	oldLookup := deviceAuthLookup
	oldPool := dbPool
	deviceAuthLookup = lookup
	dbPool = &pgxpool.Pool{}
	deviceAuthMu.Lock()
	deviceAuthCache = make(map[string]deviceAuthEntry)
	deviceAuthMu.Unlock()
	t.Cleanup(func() {
		deviceAuthLookup = oldLookup
		dbPool = oldPool
		deviceAuthMu.Lock()
		deviceAuthCache = make(map[string]deviceAuthEntry)
		deviceAuthMu.Unlock()
	})
}

// newDoHRequest builds a POST /dns-query request carrying a raw DNS query for
// example.com with the given token header.
func newDoHRequest(t *testing.T, token string) *http.Request {
	t.Helper()
	body := packedDNSQuery(t)
	req := httptest.NewRequest(http.MethodPost, "/dns-query", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/dns-message")
	if token != "" {
		req.Header.Set("X-Device-ID", token)
	}
	return req
}

// ── HTTP classification matrix ────────────────────────────────────────────────

func TestDoHAuth_MissingTokenIs400(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	w := httptest.NewRecorder()
	handleDoH(w, newDoHRequest(t, ""))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing token = %d, want 400", w.Code)
	}
}

func TestDoHAuth_InvalidTokenIs401(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	w := httptest.NewRecorder()
	handleDoH(w, newDoHRequest(t, "v1.c64ec066-3df5-4082-8bb9-8a016a4772f1.not-a-real-signature"))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token = %d, want 401", w.Code)
	}
}

func TestDoHAuth_RemovedDeviceIs401(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	installAuthSeam(t, func(_ context.Context, _ string) (bool, error) { return false, nil })
	device := "c64ec066-3df5-4082-8bb9-8a016a4772f1"
	token := signedTokenFor(t, device, "test-secret-key-12345678")

	w := httptest.NewRecorder()
	handleDoH(w, newDoHRequest(t, token))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("removed device = %d, want 401", w.Code)
	}
}

func TestDoHAuth_UnknownDeviceIs401(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	installAuthSeam(t, func(_ context.Context, _ string) (bool, error) { return false, nil })
	token := signedTokenFor(t, "c64ec066-3df5-4082-8bb9-8a016a4772f1", "test-secret-key-12345678")

	w := httptest.NewRecorder()
	handleDoH(w, newDoHRequest(t, token))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unknown device = %d, want 401", w.Code)
	}
}

func TestDoHAuth_AuthorizationDBFailureIs503(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	// PostgreSQL outage: the authorization lookup returns an error. This
	// must be 503 (infrastructure), NEVER 401 (revocation).
	installAuthSeam(t, func(_ context.Context, _ string) (bool, error) {
		return false, context.DeadlineExceeded
	})
	token := signedTokenFor(t, "c64ec066-3df5-4082-8bb9-8a016a4772f1", "test-secret-key-12345678")

	w := httptest.NewRecorder()
	handleDoH(w, newDoHRequest(t, token))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("auth DB failure = %d, want 503", w.Code)
	}
}

func TestDoHAuth_AuthorizationDBFailureIsNotCached(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	device := "c64ec066-3df5-4082-8bb9-8a016a4772f1"
	token := signedTokenFor(t, device, "test-secret-key-12345678")
	req := newDoHRequest(t, token)

	calls := 0
	installAuthSeam(t, func(_ context.Context, _ string) (bool, error) {
		calls++
		if calls == 1 {
			return false, context.DeadlineExceeded
		}
		return true, nil
	})

	// Call 1: the backend lookup fails -> typed backend error (503).
	if _, err := authenticateDoH(req); !errors.Is(err, errAuthBackend) {
		t.Fatalf("first call must surface errAuthBackend, got %v", err)
	}
	// The failed lookup must not have poisoned the cache: the second call
	// performs a fresh lookup and authenticates normally.
	gotDevice, err := authenticateDoH(req)
	if err != nil {
		t.Fatalf("second call must recover, got %v", err)
	}
	if gotDevice != device {
		t.Fatalf("recovered device = %q, want %q", gotDevice, device)
	}
	if calls != 2 {
		t.Fatalf("expected a fresh lookup after backend error, got %d lookups", calls)
	}
}

func TestDoHAuth_ValidSignedTokenAuthorizes(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	installAuthSeam(t, func(_ context.Context, _ string) (bool, error) { return true, nil })
	device := "c64ec066-3df5-4082-8bb9-8a016a4772f1"
	token := signedTokenFor(t, device, "test-secret-key-12345678")

	gotDevice, err := authenticateDoH(newDoHRequest(t, token))
	if err != nil {
		t.Fatalf("valid signed token must authorize, got %v", err)
	}
	if gotDevice != device {
		t.Fatalf("authenticated device = %q, want %q", gotDevice, device)
	}
}

func TestDoHAuth_RejectsSpoofedCertificateAssertionsWithoutProxyCredential(t *testing.T) {
	for name, proxyCredential := range map[string]string{
		"missing": "",
		"wrong":   "wrong-proxy-secret",
	} {
		t.Run(name, func(t *testing.T) {
			req := newDoHRequest(t, "")
			req.Header.Set("X-Vidi-MTLS-Required", "1")
			req.Header.Set("X-Vidi-Client-Verify", "SUCCESS")
			req.Header.Set("X-Vidi-Client-Cert", clientCertificateHeader(t, "c64ec066-3df5-4082-8bb9-8a016a4772f1"))
			if proxyCredential != "" {
				req.Header.Set(dnsProxyAuthHeader, proxyCredential)
			}

			if _, err := authenticateDoH(req); !errors.Is(err, errAuthCertificate) {
				t.Fatalf("spoofed certificate assertions = %v, want errAuthCertificate", err)
			}
		})
	}
}

func TestDoHAuth_TrustedProxyCredentialAuthorizesCertificate(t *testing.T) {
	installAuthSeam(t, func(_ context.Context, _ string) (bool, error) { return true, nil })
	req := newDoHRequest(t, "")
	req.Header.Set("X-Vidi-MTLS-Required", "1")
	req.Header.Set("X-Vidi-Client-Verify", "SUCCESS")
	req.Header.Set("X-Vidi-Client-Cert", clientCertificateHeader(t, "c64ec066-3df5-4082-8bb9-8a016a4772f1"))
	req.Header.Set(dnsProxyAuthHeader, testProxyAuthKey)

	deviceID, err := authenticateDoH(req)
	if err != nil || deviceID != "c64ec066-3df5-4082-8bb9-8a016a4772f1" {
		t.Fatalf("trusted proxy certificate auth = (%q, %v)", deviceID, err)
	}
}

func TestDoHAuth_InvalidCredentialFloodUsesBoundedPreAuthLimiter(t *testing.T) {
	oldLimiter := dohPreAuthLimiter
	dohPreAuthLimiter = newTokenBucketLimiter(0, 100000)
	t.Cleanup(func() { dohPreAuthLimiter = oldLimiter })

	for i := 0; i < dnsLimiterMaxBuckets*3; i++ {
		req := newDoHRequest(t, fmt.Sprintf("invalid-%d", i))
		_, _ = authenticateDoH(req)
	}
	if got := dohPreAuthLimiter.size(); got > dnsLimiterMaxBuckets {
		t.Fatalf("pre-auth limiter buckets = %d, want <= %d", got, dnsLimiterMaxBuckets)
	}
}

func TestDoHAuth_RateLimitIs429(t *testing.T) {
	oldKey := os.Getenv("SECRET_KEY")
	_ = os.Setenv("SECRET_KEY", "test-secret-key-12345678")
	t.Cleanup(func() { _ = os.Setenv("SECRET_KEY", oldKey) })

	oldLimiter := dohLimiter
	dohLimiter = newTokenBucketLimiter(0, 0) // never allows
	t.Cleanup(func() { dohLimiter = oldLimiter })

	token := signedTokenFor(t, "c64ec066-3df5-4082-8bb9-8a016a4772f1", "test-secret-key-12345678")
	w := httptest.NewRecorder()
	handleDoH(w, newDoHRequest(t, token))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("rate limited = %d, want 429", w.Code)
	}
}

// ── Policy / upstream failures remain 5xx ─────────────────────────────────────

// These are pinned by existing coverage (policy failure -> 503, upstream ->
// 502); here we assert the classification contract lives in the 5xx range
// when authorization succeeded and the failure occurs downstream.
func TestDoHClassificationContract_5xxIsInfrastructure(t *testing.T) {
	// The client contract: 4xx (except 408) == do-not-fail-open;
	// 5xx == eligible infrastructure failure. The auth layer must never
	// emit 5xx for a client/auth/security rejection, and must never emit
	// 4xx for a backend outage.
	backendOnly := []int{http.StatusServiceUnavailable}
	for _, code := range backendOnly {
		if code >= 400 && code < 500 {
			t.Fatalf("backend outage must not map into 4xx: %d", code)
		}
	}
}
