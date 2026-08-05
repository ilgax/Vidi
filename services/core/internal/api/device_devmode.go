package api

import (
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

	"github.com/google/uuid"
)

type devModeRequest struct {
	DevMode bool   `json:"dev_mode"`
	Proof   string `json:"proof"`
}

const devPortalProofTTL = 2 * time.Minute

type devPortalProof struct {
	DeviceID  uuid.UUID
	ExpiresAt time.Time
}

var devPortalProofs sync.Map

// HandleDevMode is called by the Android Dev Portal to toggle dev mode for a device.
// Authentication uses the same HMAC device token as the DoH proxy (X-Device-ID header).
//
//	POST /api/mdm/checkin/devmode
//	Header: X-Device-ID: v1.<uuid>.<hmac>
//	Body:   {"dev_mode": true|false}
func HandleDevMode(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 1024)

	rawHeader := r.Header.Get("X-Device-ID")
	if rawHeader == "" {
		http.Error(w, "missing X-Device-ID", http.StatusBadRequest)
		return
	}

	deviceIDStr, err := checkDeviceToken(rawHeader, os.Getenv("SECRET_KEY"), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		http.Error(w, "invalid or unauthorized device token", http.StatusUnauthorized)
		return
	}

	deviceID, err := uuid.Parse(deviceIDStr)
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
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

type devPortalAuthRequest struct {
	Passphrase string `json:"passphrase"`
	Pattern    string `json:"pattern"`
}

// HandleDevPortalAuth validates the dev portal passphrase + pattern against
// server-configured values (DEV_PORTAL_PASSPHRASE / DEV_PORTAL_PATTERN env vars).
// This keeps the secrets on the server instead of hardcoded in the APK.
func HandleDevPortalAuth(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 1024)

	rawHeader := r.Header.Get("X-Device-ID")
	if rawHeader == "" {
		http.Error(w, "missing X-Device-ID", http.StatusBadRequest)
		return
	}

	deviceIDStr, err := checkDeviceToken(rawHeader, os.Getenv("SECRET_KEY"), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		http.Error(w, "invalid or unauthorized device token", http.StatusUnauthorized)
		return
	}
	deviceID, err := uuid.Parse(deviceIDStr)
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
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

	if subtle.ConstantTimeCompare([]byte(body.Passphrase), []byte(expectedPassphrase)) != 1 ||
		subtle.ConstantTimeCompare([]byte(body.Pattern), []byte(expectedPattern)) != 1 {
		http.Error(w, "authentication failed", http.StatusForbidden)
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
