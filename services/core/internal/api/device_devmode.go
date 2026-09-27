package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/google/uuid"
)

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

	if primarySecret != "" && checkHMAC(primarySecret) {
		return deviceID, nil
	}
	if fallbackSecret != "" && checkHMAC(fallbackSecret) {
		return deviceID, nil
	}
	return "", errors.New("invalid token signature")
}
