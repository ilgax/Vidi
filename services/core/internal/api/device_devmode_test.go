package api

import (
	"testing"

	"github.com/google/uuid"

	"core/internal/security"
)

func testDeviceToken(id, secret string) string { return security.GenerateDeviceToken(id, secret) }
func TestCheckDeviceToken_InvalidFormat(t *testing.T) {
	_, err := checkDeviceToken("not-a-token", "secret", "")
	if err == nil {
		t.Error("expected error for invalid token format")
	}
}

func TestCheckDeviceToken_FallbackSecret(t *testing.T) {
	devID := uuid.New().String()
	// Sign with fallback secret
	tok := testDeviceToken(devID, "fallback-secret")
	// Verify with primary=fail, fallback=match
	got, err := checkDeviceToken(tok, "wrong-primary", "fallback-secret")
	if err != nil {
		t.Fatalf("fallback secret should validate: %v", err)
	}
	if got != devID {
		t.Errorf("expected %s, got %s", devID, got)
	}
}

func TestCheckDeviceToken_NoFallback(t *testing.T) {
	devID := uuid.New().String()
	tok := testDeviceToken(devID, "secret")
	_, err := checkDeviceToken(tok, "wrong", "")
	if err == nil {
		t.Error("expected error when no fallback and primary mismatch")
	}
}
