package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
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

// No positive auth cache: removal and rotation invalidate the next request.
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

func dnsCredentialEvent(r *http.Request, kind, id string) {
	slog.Info("DNS credential request", "event_type", kind, "device_id", id, "request_id", safeDNSRequestID(r), "method", r.Method, "dns_auth_mode", urlCredentialMode)
}

// As on Android, only failed credentials consume the source-address bucket.
// Successful school tablets sharing a NAT must not share a tiny error budget.
func rejectURLCredential(r *http.Request, id string, reason error) (string, error) {
	dnsCredentialEvent(r, "dns.credential_rejected", id)
	if !dohPreAuthLimiter.allow("preauth:" + getClientIP(r)) {
		return "", errAuthRateLimit
	}
	return "", reason
}

func authenticateURLCredential(r *http.Request) (string, error) {
	id, secret, valid := parseURLCredential(r.URL.Path)
	dnsCredentialEvent(r, "dns.request_received", id)
	if !valid {
		return rejectURLCredential(r, id, errAuthInvalidToken)
	}
	hash, active, err := lookupURLCredential(r.Context(), id)
	if err != nil {
		return "", errAuthBackend
	}
	if !active {
		dnsCredentialEvent(r, "dns.device_rejected", id)
		return rejectURLCredential(r, id, errAuthDeviceRejected)
	}
	dnsCredentialEvent(r, "dns.device_identified", id)
	supplied := sha256.Sum256([]byte(secret))
	if len(hash) != sha256.Size || subtle.ConstantTimeCompare(hash, supplied[:]) != 1 {
		return rejectURLCredential(r, id, errAuthInvalidToken)
	}
	dnsCredentialEvent(r, "dns.credential_authenticated", id)
	if !dohLimiter.allow(id) {
		return "", errAuthRateLimit
	}
	// A bounded write per device per five minutes supplies durable diagnostic
	// evidence without duplicating every query into the Blackbox event table.
	if dbPool != nil {
		_, err = dbPool.Exec(r.Context(), `UPDATE devices SET dns_credential_last_used_at=now() WHERE id=$1 AND removed_at IS NULL AND dns_credential_hash=$2 AND (dns_credential_last_used_at IS NULL OR dns_credential_last_used_at<now()-interval '5 minutes')`, id, hash)
		if err != nil {
			slog.Warn("DNS credential observation unavailable", "device_id", id)
		}
	}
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

// Record processing only after an actual DNS response, never after a parse or policy error.
type dnsResponseStatus struct {
	http.ResponseWriter
	status int
}

func (w *dnsResponseStatus) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *dnsResponseStatus) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}
