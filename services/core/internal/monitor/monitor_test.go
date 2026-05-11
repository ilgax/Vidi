package monitor

import (
	"os"
	"testing"
)

func TestEnvOr(t *testing.T) {
	key := "TEST_ENV_KEY_123"

	// Test default value when not set
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("failed to unset env: %v", err)
	}
	if got := envOr(key, "default_val"); got != "default_val" {
		t.Errorf("envOr() = %q, want %q", got, "default_val")
	}

	// Test environment value when set
	if err := os.Setenv(key, "custom_val"); err != nil {
		t.Fatalf("failed to set env: %v", err)
	}
	defer func() { _ = os.Unsetenv(key) }()
	if got := envOr(key, "default_val"); got != "custom_val" {
		t.Errorf("envOr() = %q, want %q", got, "custom_val")
	}
}
