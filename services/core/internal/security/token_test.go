package security

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeviceToken_Roundtrip(t *testing.T) {
	secret := "test-primary-secret"
	deviceID := uuid.New().String()

	// Generate
	token := GenerateDeviceToken(deviceID, secret)
	assert.True(t, strings.HasPrefix(token, "v1."))

	// Verify with primary
	uid, err := VerifyDeviceToken(token, secret, "")
	require.NoError(t, err)
	assert.Equal(t, deviceID, uid.String())
}

func TestDeviceToken_RotationFallback(t *testing.T) {
	primary := "new-primary-secret"
	fallback := "old-fallback-secret"
	deviceID := uuid.New().String()

	// Token was generated with the OLD secret (now fallback)
	oldToken := GenerateDeviceToken(deviceID, fallback)

	// Verify: trying primary fails internally, but fallback succeeds!
	uid, err := VerifyDeviceToken(oldToken, primary, fallback)
	require.NoError(t, err)
	assert.Equal(t, deviceID, uid.String())
}

func TestDeviceToken_InvalidSignature(t *testing.T) {
	secret := "test-secret"
	deviceID := uuid.New().String()

	token := GenerateDeviceToken(deviceID, secret)

	// Tamper with signature
	tampered := token[:len(token)-1] + "0"
	if tampered == token {
		tampered = token[:len(token)-1] + "1"
	}

	_, err := VerifyDeviceToken(tampered, secret, "")
	assert.ErrorIs(t, err, ErrInvalidSignature)
}

func TestDeviceToken_TamperedUUID(t *testing.T) {
	secret := "test-secret"
	deviceID := uuid.New()

	token := GenerateDeviceToken(deviceID.String(), secret)

	// Replace UUID in the middle
	anotherUUID := uuid.New().String()
	parts := strings.Split(token, ".")
	parts[1] = anotherUUID
	tampered := strings.Join(parts, ".")

	_, err := VerifyDeviceToken(tampered, secret, "")
	assert.ErrorIs(t, err, ErrInvalidSignature)
}

func TestDeviceToken_Malformed(t *testing.T) {
	_, err := VerifyDeviceToken("v1.just-two-parts", "sec", "")
	assert.ErrorIs(t, err, ErrInvalidTokenFormat)

	_, err = VerifyDeviceToken("bare-uuid-no-dots", "sec", "")
	assert.ErrorIs(t, err, ErrInvalidTokenFormat)
}
