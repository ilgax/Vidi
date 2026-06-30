package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/google/uuid"
)

type devModeRequest struct {
	DevMode bool `json:"dev_mode"`
}

// HandleDevMode is called by the Android Dev Portal to toggle dev mode for a device.
// Authentication uses the same HMAC device token as the DoH proxy (X-Device-ID header).
//
//	POST /api/mdm/checkin/devmode
//	Header: X-Device-ID: v1.<uuid>.<hmac>
//	Body:   {"dev_mode": true|false}
func HandleDevMode(w http.ResponseWriter, r *http.Request) {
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

	SetDevMode(deviceID, body.DevMode)

	slog.Info("dev mode toggled", "device_id", deviceID, "enabled", body.DevMode)
	writeJSON(w, http.StatusOK, map[string]bool{"dev_mode": body.DevMode})
}

type devPortalAuthRequest struct {
	Passphrase string `json:"passphrase"`
	Pin        string `json:"pin"`
}

// HandleDevPortalAuth validates the dev portal passphrase + PIN against
// server-configured values (DEV_PORTAL_PASSPHRASE / DEV_PORTAL_PIN env vars).
// This keeps the secrets on the server instead of hardcoded in the APK.
func HandleDevPortalAuth(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 1024)

	rawHeader := r.Header.Get("X-Device-ID")
	if rawHeader == "" {
		http.Error(w, "missing X-Device-ID", http.StatusBadRequest)
		return
	}

	_, err := checkDeviceToken(rawHeader, os.Getenv("SECRET_KEY"), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		http.Error(w, "invalid or unauthorized device token", http.StatusUnauthorized)
		return
	}

	var body devPortalAuthRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}

	expectedPassphrase := os.Getenv("DEV_PORTAL_PASSPHRASE")
	expectedPin := os.Getenv("DEV_PORTAL_PIN")
	if expectedPassphrase == "" || expectedPin == "" {
		http.Error(w, "dev portal not configured", http.StatusServiceUnavailable)
		return
	}

	if subtle.ConstantTimeCompare([]byte(body.Passphrase), []byte(expectedPassphrase)) != 1 ||
		subtle.ConstantTimeCompare([]byte(body.Pin), []byte(expectedPin)) != 1 {
		http.Error(w, "authentication failed", http.StatusForbidden)
		return
	}

	writeJSON(w, http.StatusOK, map[string]bool{"authorized": true})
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
