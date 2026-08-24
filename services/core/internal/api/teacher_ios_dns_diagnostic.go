package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const (
	iosDNSDiagnosticSettingKey = "ios_dns_diagnostic_session"
	iosDNSDiagnosticTTL        = 15 * time.Minute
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

type iosDNSDiagnosticStatus struct {
	Active                       bool       `json:"active"`
	StartedAt                    *time.Time `json:"started_at,omitempty"`
	ExpiresAt                    *time.Time `json:"expires_at,omitempty"`
	LastRequestAt                *time.Time `json:"last_request_at,omitempty"`
	ClientCertificatePresent     bool       `json:"client_certificate_present"`
	ClientCertificateVerify      string     `json:"client_certificate_verify,omitempty"`
	ClientCertificateFingerprint string     `json:"client_certificate_fingerprint,omitempty"`
	Token                        string     `json:"token,omitempty"`
}

func requireDevDiagnostic(w http.ResponseWriter, r *http.Request) bool {
	if teacherFromCtx(r.Context()).Role != "dev" {
		http.Error(w, "dev role required", http.StatusForbidden)
		return false
	}
	return true
}

func newIOSDNSDiagnosticToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate diagnostic token: %w", err)
	}
	token := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

func iosDNSDiagnosticTokenMatches(token, expectedHash string) bool {
	token = strings.TrimSpace(token)
	expectedHash = strings.TrimSpace(expectedHash)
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

func loadIOSDNSDiagnosticSession(r *http.Request) (iosDNSDiagnosticSession, bool, error) {
	on, err := IsMaintenanceMode(r.Context())
	if err != nil || !on {
		return iosDNSDiagnosticSession{}, false, err
	}

	var raw json.RawMessage
	if err := dbForContext(r.Context()).QueryRow(
		r.Context(),
		`SELECT value FROM system_settings WHERE key = $1`,
		iosDNSDiagnosticSettingKey,
	).Scan(&raw); err != nil {
		return iosDNSDiagnosticSession{}, false, nil
	}

	var session iosDNSDiagnosticSession
	if err := json.Unmarshal(raw, &session); err != nil {
		return iosDNSDiagnosticSession{}, false, err
	}
	if session.TokenHash == "" || !time.Now().Before(session.ExpiresAt) {
		return iosDNSDiagnosticSession{}, false, nil
	}
	return session, true, nil
}

func iosDNSDiagnosticStatusFromSession(session iosDNSDiagnosticSession, active bool) iosDNSDiagnosticStatus {
	status := iosDNSDiagnosticStatus{Active: active}
	if !active {
		return status
	}
	startedAt := session.StartedAt
	expiresAt := session.ExpiresAt
	status.StartedAt = &startedAt
	status.ExpiresAt = &expiresAt
	status.LastRequestAt = session.LastRequestAt
	status.ClientCertificatePresent = session.ClientCertificatePresent
	status.ClientCertificateVerify = session.ClientCertificateVerify
	status.ClientCertificateFingerprint = session.ClientCertificateFingerprint
	return status
}

func HandleTeacherIOSDNSDiagnosticStatus(w http.ResponseWriter, r *http.Request) {
	if !requireDevDiagnostic(w, r) {
		return
	}
	session, active, err := loadIOSDNSDiagnosticSession(r)
	if err != nil {
		slog.Warn("maintenance DNS diagnostic status failed", "err", err)
		http.Error(w, "diagnostic status unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, iosDNSDiagnosticStatusFromSession(session, active))
}

func HandleTeacherIOSDNSDiagnosticStart(w http.ResponseWriter, r *http.Request) {
	if !requireDevDiagnostic(w, r) {
		return
	}
	on, err := IsMaintenanceMode(r.Context())
	if err != nil || !on {
		http.Error(w, "maintenance mode must be enabled", http.StatusConflict)
		return
	}

	token, tokenHash, err := newIOSDNSDiagnosticToken()
	if err != nil {
		slog.Error("maintenance DNS diagnostic token generation failed", "err", err)
		http.Error(w, "failed to start diagnostic session", http.StatusInternalServerError)
		return
	}
	now := time.Now().UTC()
	session := iosDNSDiagnosticSession{
		TokenHash: tokenHash,
		StartedAt: now,
		ExpiresAt: now.Add(iosDNSDiagnosticTTL),
	}
	value, _ := json.Marshal(session)
	if _, err := dbForContext(r.Context()).Exec(
		r.Context(),
		`INSERT INTO system_settings (key, value)
		 VALUES ($1, $2)
		 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		iosDNSDiagnosticSettingKey,
		string(value),
	); err != nil {
		slog.Error("maintenance DNS diagnostic session store failed", "err", err)
		http.Error(w, "failed to start diagnostic session", http.StatusInternalServerError)
		return
	}

	status := iosDNSDiagnosticStatusFromSession(session, true)
	status.Token = token
	writeJSON(w, http.StatusOK, status)
}

func HandleTeacherIOSDNSDiagnosticStop(w http.ResponseWriter, r *http.Request) {
	if !requireDevDiagnostic(w, r) {
		return
	}
	if _, err := dbForContext(r.Context()).Exec(
		r.Context(),
		`DELETE FROM system_settings WHERE key = $1`,
		iosDNSDiagnosticSettingKey,
	); err != nil {
		slog.Error("maintenance DNS diagnostic session delete failed", "err", err)
		http.Error(w, "failed to stop diagnostic session", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, iosDNSDiagnosticStatus{Active: false})
}
