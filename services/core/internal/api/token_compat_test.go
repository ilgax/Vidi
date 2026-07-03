package api

import (
	"testing"

	"core/internal/security"

	"github.com/google/uuid"
)

// TestCheckDeviceToken_MatchesSecurityPackage verifies that the local
// checkDeviceToken function in device_devmode.go produces identical results
// to the canonical security.VerifyDeviceToken for valid and invalid tokens.
// This guards against drift across the 4 copies of the HMAC verification logic.
func TestCheckDeviceToken_MatchesSecurityPackage(t *testing.T) {
	primary := "test-primary-secret-v1"
	fallback := "test-fallback-secret-v1"

	tests := []struct {
		name      string
		token     string
		expectErr bool
	}{
		{"valid primary", "", false},
		{"valid fallback", "fallback", false},
		{"invalid signature", "tampered", true},
		{"malformed", "not-a-token", true},
		{"empty", "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			deviceID := uuid.New().String()

			var token string
			switch tc.name {
			case "valid primary":
				token = security.GenerateDeviceToken(deviceID, primary)
			case "valid fallback":
				token = security.GenerateDeviceToken(deviceID, fallback)
			case "invalid signature":
				token = security.GenerateDeviceToken(deviceID, primary)
				token = token[:len(token)-1] + "0"
				if token == security.GenerateDeviceToken(deviceID, primary) {
					token = token[:len(token)-1] + "1"
				}
			case "malformed":
				token = "not-a-token"
			case "empty":
				token = ""
			}

			localID, localErr := checkDeviceToken(token, primary, fallback)
			secUID, secErr := security.VerifyDeviceToken(token, primary, fallback)

			if tc.expectErr {
				if localErr == nil {
					t.Errorf("checkDeviceToken: expected error, got nil (device=%s)", localID)
				}
				if secErr == nil {
					t.Errorf("security.VerifyDeviceToken: expected error, got nil (device=%s)", secUID.String())
				}
				return
			}

			if localErr != nil {
				t.Fatalf("checkDeviceToken: unexpected error: %v", localErr)
			}
			if secErr != nil {
				t.Fatalf("security.VerifyDeviceToken: unexpected error: %v", secErr)
			}
			if localID != secUID.String() {
				t.Errorf("device ID mismatch: local=%s, security=%s", localID, secUID.String())
			}
			if localID != deviceID {
				t.Errorf("device ID mismatch: got=%s, want=%s", localID, deviceID)
			}
		})
	}
}
