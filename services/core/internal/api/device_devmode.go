package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
)

type devModeRequest struct {
	DevMode bool   `json:"dev_mode"`
	Proof   string `json:"proof"`
}

const (
	devPortalChallengeTTL = 2 * time.Minute
	devPortalProofTTL     = 2 * time.Minute
)

type devPortalChallenge struct {
	DeviceID  uuid.UUID
	ExpiresAt time.Time
}

type devPortalProof struct {
	DeviceID  uuid.UUID
	ExpiresAt time.Time
}

var (
	devPortalChallenges sync.Map
	devPortalProofs     sync.Map
)

// HandleDevMode is called by the Android Dev Portal to toggle dev mode for a device.
// Authentication uses the same HMAC device token as the DoH proxy (X-Device-ID header).
//
//	POST /api/mdm/checkin/devmode
//	Header: X-Device-ID: v1.<uuid>.<hmac>
//	Body:   {"dev_mode": true|false}
func HandleDevMode(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 1024)

	deviceID, status, message := authenticatedDevPortalDevice(r)
	if status != 0 {
		http.Error(w, message, status)
		return
	}

	blocked, err := devPortalBlocked(r.Context(), deviceID)
	if err != nil {
		slog.Error("dev mode: failed to read block state", "device_id", deviceID, "err", err)
		http.Error(w, "dev mode unavailable", http.StatusServiceUnavailable)
		return
	}
	if blocked {
		http.Error(w, "dev portal disabled for this device", http.StatusForbidden)
		return
	}

	var body devModeRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}
	if body.DevMode && !consumeDevPortalProof(body.Proof, deviceID, time.Now()) {
		http.Error(w, "valid developer portal proof required", http.StatusForbidden)
		return
	}

	SetDevMode(deviceID, body.DevMode)

	slog.Info("dev mode toggled", "device_id", deviceID, "enabled", body.DevMode)
	writeJSON(w, http.StatusOK, map[string]bool{"dev_mode": body.DevMode})
}

type devPortalPassphraseRequest struct {
	Passphrase string `json:"passphrase"`
}

type devPortalAuthRequest struct {
	Challenge string `json:"challenge"`
	Pattern   string `json:"pattern"`
}

func authenticatedDevPortalDevice(r *http.Request) (uuid.UUID, int, string) {
	rawHeader := r.Header.Get("X-Device-ID")
	if rawHeader == "" {
		return uuid.Nil, http.StatusBadRequest, "missing X-Device-ID"
	}

	deviceIDStr, err := checkDeviceToken(rawHeader, os.Getenv("SECRET_KEY"), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		return uuid.Nil, http.StatusUnauthorized, "invalid or unauthorized device token"
	}

	deviceID, err := uuid.Parse(deviceIDStr)
	if err != nil {
		return uuid.Nil, http.StatusBadRequest, "invalid device id"
	}
	return deviceID, 0, ""
}

// devPortalBlocked reports whether the device's dev portal access is disabled
// by a dev-role account. Enforcement is server-side: blocked devices cannot
// obtain a passphrase challenge, a pattern proof, or enable dev mode.
func devPortalBlocked(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var blocked bool
	err := db.Pool.QueryRow(ctx,
		"SELECT dev_portal_blocked FROM devices WHERE id = $1", deviceID,
	).Scan(&blocked)
	if err != nil {
		return false, err
	}
	return blocked, nil
}

// HandleDevPortalPassphrase validates the first developer-portal factor and
// issues a short-lived, device-bound challenge for the ring pattern step.
func HandleDevPortalPassphrase(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 1024)

	deviceID, status, message := authenticatedDevPortalDevice(r)
	if status != 0 {
		http.Error(w, message, status)
		return
	}

	blocked, err := devPortalBlocked(r.Context(), deviceID)
	if err != nil {
		slog.Error("dev portal: failed to read block state", "device_id", deviceID, "err", err)
		http.Error(w, "dev portal unavailable", http.StatusServiceUnavailable)
		return
	}
	if blocked {
		http.Error(w, "dev portal disabled for this device", http.StatusForbidden)
		return
	}

	var body devPortalPassphraseRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}

	expectedPassphrase := os.Getenv("DEV_PORTAL_PASSPHRASE")
	expectedPattern := os.Getenv("DEV_PORTAL_PATTERN")
	if expectedPassphrase == "" || expectedPattern == "" {
		http.Error(w, "dev portal not configured", http.StatusServiceUnavailable)
		return
	}

	if subtle.ConstantTimeCompare([]byte(body.Passphrase), []byte(expectedPassphrase)) != 1 {
		http.Error(w, "authentication failed", http.StatusForbidden)
		return
	}

	challenge, err := issueDevPortalChallenge(deviceID, time.Now())
	if err != nil {
		slog.Error("failed to issue dev portal challenge", "device_id", deviceID, "error", err)
		http.Error(w, "failed to verify developer passphrase", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"authorized":         true,
		"challenge":          challenge,
		"expires_in_seconds": int(devPortalChallengeTTL.Seconds()),
	})
}

// HandleDevPortalAuth validates the ring pattern against a passphrase
// challenge and issues the one-time proof used by the dev-mode endpoint.
func HandleDevPortalAuth(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 1024)

	deviceID, status, message := authenticatedDevPortalDevice(r)
	if status != 0 {
		http.Error(w, message, status)
		return
	}

	blocked, err := devPortalBlocked(r.Context(), deviceID)
	if err != nil {
		slog.Error("dev portal: failed to read block state", "device_id", deviceID, "err", err)
		http.Error(w, "dev portal unavailable", http.StatusServiceUnavailable)
		return
	}
	if blocked {
		http.Error(w, "dev portal disabled for this device", http.StatusForbidden)
		return
	}

	var body devPortalAuthRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}

	expectedPassphrase := os.Getenv("DEV_PORTAL_PASSPHRASE")
	expectedPattern := os.Getenv("DEV_PORTAL_PATTERN")
	if expectedPassphrase == "" || expectedPattern == "" {
		http.Error(w, "dev portal not configured", http.StatusServiceUnavailable)
		return
	}

	if !consumeDevPortalChallenge(
		body.Challenge,
		deviceID,
		body.Pattern,
		expectedPattern,
		time.Now(),
	) {
		http.Error(w, "valid developer pattern challenge required", http.StatusForbidden)
		return
	}

	proof, err := issueDevPortalProof(deviceID, time.Now())
	if err != nil {
		slog.Error("failed to issue dev portal proof", "device_id", deviceID, "error", err)
		http.Error(w, "failed to authorize developer portal", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"authorized":         true,
		"proof":              proof,
		"expires_in_seconds": int(devPortalProofTTL.Seconds()),
	})
}

func issueDevPortalChallenge(deviceID uuid.UUID, now time.Time) (string, error) {
	pruneExpiredDevPortalChallenges(now)
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	challenge := base64.RawURLEncoding.EncodeToString(raw)
	devPortalChallenges.Store(challenge, devPortalChallenge{
		DeviceID:  deviceID,
		ExpiresAt: now.Add(devPortalChallengeTTL),
	})
	return challenge, nil
}

func consumeDevPortalChallenge(
	challenge string,
	deviceID uuid.UUID,
	pattern string,
	expectedPattern string,
	now time.Time,
) bool {
	if challenge == "" || subtle.ConstantTimeCompare([]byte(pattern), []byte(expectedPattern)) != 1 {
		return false
	}
	pruneExpiredDevPortalChallenges(now)
	value, ok := devPortalChallenges.Load(challenge)
	if !ok {
		return false
	}
	issued, ok := value.(devPortalChallenge)
	if !ok || issued.DeviceID != deviceID || !now.Before(issued.ExpiresAt) {
		return false
	}
	_, ok = devPortalChallenges.LoadAndDelete(challenge)
	return ok
}

func pruneExpiredDevPortalChallenges(now time.Time) {
	devPortalChallenges.Range(func(key, value any) bool {
		issued, ok := value.(devPortalChallenge)
		if !ok || !now.Before(issued.ExpiresAt) {
			devPortalChallenges.Delete(key)
		}
		return true
	})
}

func issueDevPortalProof(deviceID uuid.UUID, now time.Time) (string, error) {
	pruneExpiredDevPortalProofs(now)
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	proof := base64.RawURLEncoding.EncodeToString(raw)
	devPortalProofs.Store(proof, devPortalProof{DeviceID: deviceID, ExpiresAt: now.Add(devPortalProofTTL)})
	return proof, nil
}

func consumeDevPortalProof(proof string, deviceID uuid.UUID, now time.Time) bool {
	if proof == "" {
		return false
	}
	value, ok := devPortalProofs.LoadAndDelete(proof)
	if !ok {
		return false
	}
	issued, ok := value.(devPortalProof)
	return ok && issued.DeviceID == deviceID && now.Before(issued.ExpiresAt)
}

func pruneExpiredDevPortalProofs(now time.Time) {
	devPortalProofs.Range(func(key, value any) bool {
		issued, ok := value.(devPortalProof)
		if !ok || !now.Before(issued.ExpiresAt) {
			devPortalProofs.Delete(key)
		}
		return true
	})
}

// checkDeviceToken verifies a Vidi v1 HMAC-signed device token.
// Format: "v1.<device_uuid>.<hex_hmac_sha256>"
func checkDeviceToken(tokenStr, primarySecret, fallbackSecret string) (string, error) {
	parts := strings.Split(tokenStr, ".")
	if len(parts) != 3 || parts[0] != "v1" {
		return "", errors.New("invalid token format")
	}
	prefix := parts[0]
	deviceID := parts[1]
	signature := parts[2]
	msg := prefix + "." + deviceID

	checkHMAC := func(secret string) bool {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(msg))
		expected := hex.EncodeToString(mac.Sum(nil))
		return hmac.Equal([]byte(signature), []byte(expected))
	}

	if checkHMAC(primarySecret) {
		return deviceID, nil
	}
	if fallbackSecret != "" && checkHMAC(fallbackSecret) {
		return deviceID, nil
	}
	return "", errors.New("invalid token signature")
}
