package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

const urlCredentialMode = "url_credential_v2"

// Parse only a canonical UUID and exactly 32 bytes of unpadded URL-safe entropy.
// Never return errors containing input. Malformed paths are never reflected.
func parseURLCredential(path string) (string, string, bool) {
	parts := strings.Split(path, "/")
	if len(parts) != 4 || parts[1] != "dns-query" {
		return "", "", false
	}
	id := parts[2]
	if !isUUIDString(id) || id == "00000000-0000-0000-0000-000000000000" || strings.ToLower(id) != id {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != parts[3] {
		return id, "", false
	}
	return id, parts[3], true
}

// Authoritative lookup used only on positive-cache misses.
var lookupURLCredential = lookupDeviceAuthorization

// Android, legacy mTLS and DNS v2 resolve through the same authoritative row.
func lookupDeviceAuthorization(ctx context.Context, id string) ([]byte, bool, error) {
	var hash []byte
	err := dbPool.QueryRow(ctx, deviceAuthSQL, id).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return hash, err == nil, err
}

// Claims are untrusted until the verifier comparison succeeds. Never attach a
// canonical device_id to rejected requests, including backend/limiter failures.
func rejectURLCredential(r *http.Request, id string, reason error) (string, error) {
	slog.Warn("DNS credential rejected", "event_type", "dns.credential_rejected", "claimed_device_id", id, "reason", reason.Error(), "request_id", safeDNSRequestID(r), "method", r.Method, "dns_auth_mode", urlCredentialMode)
	return "", reason
}

var dohV2PreDBLimiter = newTokenBucketLimiter(
	envFloat("DNS_V2_PREDB_RATE_LIMIT_RATE", 500),
	envFloat("DNS_V2_PREDB_RATE_LIMIT_BURST", 2000),
)

func authenticateURLCredential(r *http.Request) (string, error) {
	id, secret, valid := parseURLCredential(r.URL.Path)
	if !valid {
		return rejectURLCredential(r, id, errAuthInvalidToken)
	}
	if !dohV2PreDBLimiter.allow(getClientIP(r)) {
		return rejectURLCredential(r, id, errAuthRateLimit)
	}
	key := credentialCacheKey{id: id, digest: sha256.Sum256([]byte(secret))}
	if err := urlCredentialState.authenticate(r.Context(), key); err != nil {
		return rejectURLCredential(r, id, err)
	}
	if !dohLimiter.allow(id) {
		return rejectURLCredential(r, id, errAuthRateLimit)
	}
	urlCredentialState.observe(r.Context(), key)
	return id, nil
}

// Dispatch credential URLs before ServeMux (which redirects malformed paths)
// and Sentry's request/tracing middleware (which records complete URLs).
// No secret-bearing request is ever handed to either component.
func credentialSafeHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Path == "/dns-query" || strings.HasPrefix(r.URL.Path, "/dns-query/") || strings.HasPrefix(r.URL.RawPath, "/dns-query/") {
			w.Header().Set("Cache-Control", "no-store")
			handleDoH(w, r)
			return
		}
		if r.URL.Path == tunnelPath && r.URL.RawPath == "" && r.URL.RawQuery == "" {
			handleTunnel(w, r)
			return
		}
		// nginx can route a normalized URI while forwarding the original path.
		// Never let an unknown/dot-segment/double-slash path reach redirects or
		// URL-capturing middleware, even when it disguises the DNS prefix.
		if (r.URL.Path != "/health" && r.URL.Path != "/metrics") || r.URL.RawQuery != "" || r.URL.RawPath != "" {
			http.Error(w, "Not Found", http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}
