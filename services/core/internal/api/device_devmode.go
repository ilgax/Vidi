package api

import (
	"net/http"
	"os"

	"github.com/google/uuid"

	"core/internal/security"
)

// verifyDeviceHeader authenticates the HMAC-signed X-Device-ID header shared by
// every device endpoint, accepting the rotation fallback secret.
func verifyDeviceHeader(r *http.Request) (uuid.UUID, error) {
	return security.VerifyDeviceToken(r.Header.Get("X-Device-ID"), jwtSecret(), os.Getenv("SECRET_KEY_K1"))
}

// authenticatedDeviceToken returns the device UUID, or the status and message
// the caller should respond with.
func authenticatedDeviceToken(r *http.Request) (uuid.UUID, int, string) {
	if r.Header.Get("X-Device-ID") == "" {
		return uuid.Nil, http.StatusBadRequest, "missing X-Device-ID"
	}
	deviceID, err := verifyDeviceHeader(r)
	if err != nil {
		return uuid.Nil, http.StatusUnauthorized, "invalid or unauthorized device token"
	}
	return deviceID, 0, ""
}
