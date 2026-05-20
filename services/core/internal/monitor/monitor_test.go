package monitor

import (
	"os"
	"testing"
)

func TestEnvOr(t *testing.T) {
	t.Parallel()

	keyUnset := "TEST_ENV_KEY_123"
	if got := envOr(keyUnset, "default_val"); got != "default_val" {
		t.Errorf("envOr() unset = %q, want %q", got, "default_val")
	}

	keySet := "TEST_ENV_KEY_456"
	if err := os.Setenv(keySet, "custom_val"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(keySet) })
	if got := envOr(keySet, "default_val"); got != "custom_val" {
		t.Errorf("envOr() set = %q, want %q", got, "custom_val")
	}
}

func TestEnvOrEmptyString(t *testing.T) {
	t.Parallel()

	key := "TEST_ENV_KEY_EMPTY"
	if err := os.Setenv(key, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	if got := envOr(key, "fallback"); got != "fallback" {
		t.Errorf("envOr() with empty string = %q, want fallback", got)
	}
}

func TestEnvOrUnset(t *testing.T) {
	t.Parallel()

	key := "TEST_ENV_KEY_UNSET"
	_ = os.Unsetenv(key)

	if got := envOr(key, "sensible_default"); got != "sensible_default" {
		t.Errorf("envOr() = %q, want %q", got, "sensible_default")
	}
}
