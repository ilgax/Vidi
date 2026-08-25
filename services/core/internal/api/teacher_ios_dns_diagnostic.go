package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	iosDNSDiagnosticSettingKey = "ios_dns_diagnostic_session"
	iosDNSDiagnosticTTL        = 15 * time.Minute
	iosDNSDiagnosticPanelURL   = "https://panel.umitylmz.com"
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

type iosDNSDiagnosticProfileVariant struct {
	WithIdentity  bool
	SystemScope   bool
	AlwaysConnect bool
	Filename      string
}

var (
	iosDNSDiagnosticVariantA = iosDNSDiagnosticProfileVariant{Filename: "vidi-dns-diagnostic-a.mobileconfig"}
	iosDNSDiagnosticVariantB = iosDNSDiagnosticProfileVariant{WithIdentity: true, Filename: "vidi-dns-diagnostic-b.mobileconfig"}
	iosDNSDiagnosticVariantC = iosDNSDiagnosticProfileVariant{WithIdentity: true, SystemScope: true, Filename: "vidi-dns-diagnostic-c.mobileconfig"}
	iosDNSDiagnosticVariantD = iosDNSDiagnosticProfileVariant{WithIdentity: true, SystemScope: true, AlwaysConnect: true, Filename: "vidi-dns-diagnostic-d.mobileconfig"}
)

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

func diagnosticDoHURL(token string, withIdentity bool) (string, error) {
	baseURL := iosDNSDiagnosticPanelURL
	if withIdentity {
		baseURL = strings.TrimSpace(mdmServerURL)
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", fmt.Errorf("diagnostic base URL is not a valid HTTPS URL")
	}
	u.Path = "/dns-diagnostic/" + token + "/dns-query"
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func diagnosticProfileXML(token string, variant iosDNSDiagnosticProfileVariant) ([]byte, error) {
	serverURL, err := diagnosticDoHURL(token, variant.WithIdentity)
	if err != nil {
		return nil, err
	}

	profileUUID := strings.ToUpper(uuid.NewString())
	dnsUUID := strings.ToUpper(uuid.NewString())
	identityPayload := ""
	certificateReference := ""
	payloadScope := ""
	onDemandRules := ""

	if variant.SystemScope {
		payloadScope = `
    <key>PayloadScope</key>
    <string>System</string>`
	}
	if variant.AlwaysConnect {
		onDemandRules = `
            <key>OnDemandRules</key>
            <array>
                <dict>
                    <key>Action</key>
                    <string>Connect</string>
                </dict>
            </array>`
	}

	if variant.WithIdentity {
		identityID := uuid.New()
		p12Bytes, err := generateDeviceP12(identityID)
		if err != nil {
			return nil, fmt.Errorf("generate diagnostic identity: %w", err)
		}
		identityUUID := strings.ToUpper(uuid.NewString())
		certificateReference = fmt.Sprintf(`
                <key>PayloadCertificateUUID</key>
                <string>%s</string>`, identityUUID)
		identityPayload = fmt.Sprintf(`
        <dict>
            <key>PayloadType</key>
            <string>com.apple.security.pkcs12</string>
            <key>PayloadVersion</key>
            <integer>1</integer>
            <key>PayloadIdentifier</key>
            <string>com.vidi.dnsdiagnostic.identity.%s</string>
            <key>PayloadUUID</key>
            <string>%s</string>
            <key>PayloadDisplayName</key>
            <string>Vidi Diagnostic Identity</string>
            <key>PayloadContent</key>
            <data>%s</data>
            <key>Password</key>
            <string>%s</string>
        </dict>`, identityUUID, identityUUID,
			base64.StdEncoding.EncodeToString(p12Bytes), html.EscapeString(p12PasswordFor(identityID.String())))
	}

	profile := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>PayloadType</key>
    <string>Configuration</string>
    <key>PayloadVersion</key>
    <integer>1</integer>
    <key>PayloadIdentifier</key>
    <string>com.vidi.dnsdiagnostic.%s</string>
    <key>PayloadUUID</key>
    <string>%s</string>
    <key>PayloadDisplayName</key>
    <string>Vidi DNS Diagnostic</string>
    <key>PayloadDescription</key>
    <string>Temporary Vidi DNS diagnostic profile. Remove it immediately after testing.</string>
    <key>PayloadOrganization</key>
    <string>Vidi</string>
    <key>PayloadRemovalDisallowed</key>
    <false/>%s
    <key>PayloadContent</key>
    <array>%s
        <dict>
            <key>PayloadType</key>
            <string>com.apple.dnsSettings.managed</string>
            <key>PayloadVersion</key>
            <integer>1</integer>
            <key>PayloadIdentifier</key>
            <string>com.vidi.dnsdiagnostic.dns.%s</string>
            <key>PayloadUUID</key>
            <string>%s</string>
            <key>PayloadDisplayName</key>
            <string>Vidi Diagnostic DNS</string>
            <key>DNSSettings</key>
            <dict>
                <key>DNSProtocol</key>
                <string>HTTPS</string>
                <key>ServerURL</key>
                <string>%s</string>%s
            </dict>%s
        </dict>
    </array>
</dict>
</plist>`, profileUUID, profileUUID, payloadScope, identityPayload, dnsUUID, dnsUUID, html.EscapeString(serverURL), certificateReference, onDemandRules)

	body := []byte(profile)
	if profileSigningRequired() {
		body, err = signConfigurationProfile(body)
		if err != nil {
			return nil, fmt.Errorf("sign diagnostic profile: %w", err)
		}
	}
	return body, nil
}

func handleTeacherIOSDNSDiagnosticProfile(w http.ResponseWriter, r *http.Request, token string, variant iosDNSDiagnosticProfileVariant) {
	if !requireDevDiagnostic(w, r) {
		return
	}
	session, active, err := loadIOSDNSDiagnosticSession(r)
	if err != nil || !active || !iosDNSDiagnosticTokenMatches(token, session.TokenHash) {
		http.NotFound(w, r)
		return
	}

	body, err := diagnosticProfileXML(token, variant)
	if err != nil {
		slog.Error("maintenance DNS diagnostic profile generation failed", "with_identity", variant.WithIdentity, "system_scope", variant.SystemScope, "always_connect", variant.AlwaysConnect, "err", err)
		http.Error(w, "failed to generate diagnostic profile", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, variant.Filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func HandleTeacherIOSDNSDiagnosticProfileA(w http.ResponseWriter, r *http.Request, token string) {
	handleTeacherIOSDNSDiagnosticProfile(w, r, strings.TrimSpace(token), iosDNSDiagnosticVariantA)
}

func HandleTeacherIOSDNSDiagnosticProfileB(w http.ResponseWriter, r *http.Request, token string) {
	handleTeacherIOSDNSDiagnosticProfile(w, r, strings.TrimSpace(token), iosDNSDiagnosticVariantB)
}

func HandleTeacherIOSDNSDiagnosticProfileC(w http.ResponseWriter, r *http.Request, token string) {
	handleTeacherIOSDNSDiagnosticProfile(w, r, strings.TrimSpace(token), iosDNSDiagnosticVariantC)
}

func HandleTeacherIOSDNSDiagnosticProfileD(w http.ResponseWriter, r *http.Request, token string) {
	handleTeacherIOSDNSDiagnosticProfile(w, r, strings.TrimSpace(token), iosDNSDiagnosticVariantD)
}
