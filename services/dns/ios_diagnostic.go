package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"codeberg.org/miekg/dns"
)

const (
	iosDNSDiagnosticSettingKey = "ios_dns_diagnostic_session"
	maintenanceSettingKey      = "maintenance_mode"
	iosDNSDiagnosticPrefix     = "/dns-diagnostic/"
	iosDNSDiagnosticSuffix     = "/dns-query"
	iosDNSDiagnosticAddr       = ":8054"
)

type iosDNSDiagnosticSession struct {
	TokenHash                    string     `json:"token_hash"`
	StartedAt                    time.Time  `json:"started_at"`
	ExpiresAt                    time.Time  `json:"expires_at"`
	LastRequestAt                *time.Time `json:"last_request_at,omitempty"`
	ClientCertificatePresent     bool       `json:"client_certificate_present"`
	ClientCertificateVerify      string     `json:"client_certificate_verify,omitempty"`
	ClientCertificateFingerprint string     `json:"client_certificate_fingerprint,omitempty"`
}

var (
	iosDNSDiagnosticLimiter = newTokenBucketLimiter(50, 200)
	iosDNSDiagnosticForward = forwardUpstream
)

func iosDNSDiagnosticTokenFromPath(path string) (string, bool) {
	if !strings.HasPrefix(path, iosDNSDiagnosticPrefix) || !strings.HasSuffix(path, iosDNSDiagnosticSuffix) {
		return "", false
	}
	token := strings.TrimSuffix(strings.TrimPrefix(path, iosDNSDiagnosticPrefix), iosDNSDiagnosticSuffix)
	if token == "" || strings.Contains(token, "/") {
		return "", false
	}
	return token, true
}

func iosDNSDiagnosticTokenMatches(token, expectedHash string) bool {
	if token == "" || expectedHash == "" {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	actual := hex.EncodeToString(sum[:])
	if len(actual) != len(expectedHash) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expectedHash)) == 1
}

func loadIOSDNSDiagnosticSession(ctx context.Context, token string) (iosDNSDiagnosticSession, bool) {
	if dbPool == nil {
		return iosDNSDiagnosticSession{}, false
	}

	var maintenanceRaw json.RawMessage
	if err := dbPool.QueryRow(ctx,
		`SELECT value FROM system_settings WHERE key = $1`, maintenanceSettingKey,
	).Scan(&maintenanceRaw); err != nil {
		return iosDNSDiagnosticSession{}, false
	}
	var maintenance bool
	if err := json.Unmarshal(maintenanceRaw, &maintenance); err != nil || !maintenance {
		return iosDNSDiagnosticSession{}, false
	}

	var raw json.RawMessage
	if err := dbPool.QueryRow(ctx,
		`SELECT value FROM system_settings WHERE key = $1`, iosDNSDiagnosticSettingKey,
	).Scan(&raw); err != nil {
		return iosDNSDiagnosticSession{}, false
	}
	var session iosDNSDiagnosticSession
	if err := json.Unmarshal(raw, &session); err != nil {
		return iosDNSDiagnosticSession{}, false
	}
	if !time.Now().Before(session.ExpiresAt) || !iosDNSDiagnosticTokenMatches(token, session.TokenHash) {
		return iosDNSDiagnosticSession{}, false
	}
	return session, true
}

func iosDNSDiagnosticCertificateState(r *http.Request) (verify string, present bool, fingerprint string) {
	verify = strings.TrimSpace(r.Header.Get("X-Vidi-Client-Verify"))
	present = strings.TrimSpace(r.Header.Get("X-Vidi-Client-Cert")) != ""
	fingerprint = strings.TrimSpace(r.Header.Get("X-Vidi-Client-Fingerprint"))
	if verify == "" {
		verify = "NONE"
	}
	return verify, present, fingerprint
}

func recordIOSDNSDiagnosticObservation(ctx context.Context, session iosDNSDiagnosticSession, verify string, present bool, fingerprint string) {
	if dbPool == nil {
		return
	}
	now := time.Now().UTC()
	session.LastRequestAt = &now
	session.ClientCertificatePresent = present
	session.ClientCertificateVerify = verify
	session.ClientCertificateFingerprint = fingerprint
	value, err := json.Marshal(session)
	if err != nil {
		return
	}
	if _, err := dbPool.Exec(ctx,
		`UPDATE system_settings SET value = $2 WHERE key = $1`,
		iosDNSDiagnosticSettingKey,
		string(value),
	); err != nil {
		slog.Warn("iOS DNS diagnostic observation update failed", "err", err)
	}
}

func handleIOSDNSDiagnostic(w http.ResponseWriter, r *http.Request) {
	token, ok := iosDNSDiagnosticTokenFromPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	session, active := loadIOSDNSDiagnosticSession(r.Context(), token)
	if !active {
		http.NotFound(w, r)
		return
	}

	clientIP := getClientIP(r)
	if !iosDNSDiagnosticLimiter.allow("ios-dns-diagnostic:" + clientIP) {
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		return
	}

	body, status, err := readDNSMessage(r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	msg := new(dns.Msg)
	msg.Data = body
	if err := msg.Unpack(); err != nil || len(msg.Question) != 1 {
		http.Error(w, "invalid dns message", http.StatusBadRequest)
		return
	}
	if _, ok := normalizeDNSName(msg.Question[0].Header().Name); !ok {
		http.Error(w, "invalid dns question name", http.StatusBadRequest)
		return
	}

	verify, certPresent, fingerprint := iosDNSDiagnosticCertificateState(r)
	recordIOSDNSDiagnosticObservation(r.Context(), session, verify, certPresent, fingerprint)
	slog.Info(
		"iOS DNS diagnostic request",
		"client_ip", clientIP,
		"method", r.Method,
		"client_cert_verify", verify,
		"client_cert_present", certPresent,
		"client_cert_fingerprint", fingerprint,
	)

	// Diagnostic traffic intentionally bypasses Vidi policy, device auth,
	// normal DNS telemetry, WebSocket logging, and the shared response cache.
	reply, err := iosDNSDiagnosticForward(msg)
	if err != nil || reply == nil {
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	if err := reply.Pack(); err != nil {
		http.Error(w, "pack error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/dns-message")
	_, _ = w.Write(reply.Data)
}

func startIOSDNSDiagnosticServer() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIOSDNSDiagnostic)
	server := &http.Server{
		Addr:              iosDNSDiagnosticAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		slog.Info("iOS DNS maintenance diagnostic listener ready", "addr", iosDNSDiagnosticAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("iOS DNS diagnostic server failed", "err", err)
		}
	}()
}

func init() {
	startIOSDNSDiagnosticServer()
}
