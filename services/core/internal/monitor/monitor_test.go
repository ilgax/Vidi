package monitor

import (
	"os"
	"testing"
)

func TestEnvOr(t *testing.T) {
	key := "TEST_ENV_KEY_123"

	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("failed to unset env: %v", err)
	}
	if got := envOr(key, "default_val"); got != "default_val" {
		t.Errorf("envOr() = %q, want %q", got, "default_val")
	}

	if err := os.Setenv(key, "custom_val"); err != nil {
		t.Fatalf("failed to set env: %v", err)
	}
	defer func() { _ = os.Unsetenv(key) }()
	if got := envOr(key, "default_val"); got != "custom_val" {
		t.Errorf("envOr() = %q, want %q", got, "custom_val")
	}
}

func TestEnvOrEmptyString(t *testing.T) {
	key := "TEST_ENV_KEY_EMPTY"
	if err := os.Setenv(key, ""); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Unsetenv(key) }()

	if got := envOr(key, "fallback"); got != "fallback" {
		t.Errorf("envOr() with empty string = %q, want fallback", got)
	}
}

func TestEnvOrUnset(t *testing.T) {
	key := "TEST_ENV_KEY_UNSET"
	_ = os.Unsetenv(key)

	if got := envOr(key, "sensible_default"); got != "sensible_default" {
		t.Errorf("envOr() = %q, want %q", got, "sensible_default")
	}
}
