package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const CurrentTokenPrefix = "v1"

var (
	ErrInvalidTokenFormat = errors.New("invalid token format")
	ErrUnsupportedPrefix  = errors.New("unsupported token prefix")
	ErrInvalidSignature   = errors.New("invalid token signature")
	ErrInvalidUUID        = errors.New("invalid device UUID in token")
)

// GenerateDeviceToken creates a new v1 static HMAC-signed device token.
func GenerateDeviceToken(deviceID, secret string) string {
	msg := fmt.Sprintf("%s.%s", CurrentTokenPrefix, deviceID)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(msg))
	sig := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s.%s", msg, sig)
}

// VerifyDeviceToken verifies a signed token using the primary secret,
// and falls back to fallbackSecret if verification fails (to support zero-downtime rotation).
func VerifyDeviceToken(tokenStr, primarySecret, fallbackSecret string) (uuid.UUID, error) {
	parts := strings.Split(tokenStr, ".")
	if len(parts) != 3 {
		return uuid.Nil, ErrInvalidTokenFormat
	}

	prefix := parts[0]
	deviceIDStr := parts[1]
	signature := parts[2]

	if prefix != CurrentTokenPrefix {
		return uuid.Nil, ErrUnsupportedPrefix
	}

	uid, err := uuid.Parse(deviceIDStr)
	if err != nil {
		return uuid.Nil, ErrInvalidUUID
	}

	msg := fmt.Sprintf("%s.%s", prefix, deviceIDStr)

	// Check primary secret
	if checkMAC(msg, signature, primarySecret) {
		return uid, nil
	}

	// Check fallback secret
	if fallbackSecret != "" && checkMAC(msg, signature, fallbackSecret) {
		return uid, nil
	}

	return uuid.Nil, ErrInvalidSignature
}

func checkMAC(msg, signature, secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(msg))
	expectedMAC := hex.EncodeToString(mac.Sum(nil))
	// Constant-time comparison is important for security
	return hmac.Equal([]byte(signature), []byte(expectedMAC))
}
