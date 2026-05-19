package api

import (
	"os"
	"testing"
)

func TestEnvIntDefault(t *testing.T) {
	key := "TEST_ENV_INT_DEFAULT_98765"
	_ = os.Unsetenv(key)

	got := envInt(key, 42)
	if got != 42 {
		t.Errorf("expected 42, got %d", got)
	}
}

func TestEnvIntFromEnv(t *testing.T) {
	key := "TEST_ENV_INT_VALUE_98765"
	if err := os.Setenv(key, "99"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 42)
	if got != 99 {
		t.Errorf("expected 99, got %d", got)
	}
}

func TestEnvIntInvalidValue(t *testing.T) {
	key := "TEST_ENV_INT_INVALID_98765"
	if err := os.Setenv(key, "not-a-number"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 77)
	if got != 77 {
		t.Errorf("expected default 77, got %d", got)
	}
}

func TestEnvIntZero(t *testing.T) {
	key := "TEST_ENV_INT_ZERO_98765"
	if err := os.Setenv(key, "0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 10)
	if got != 0 {
		t.Errorf("expected 0, got %d", got)
	}
}

func TestEnvIntNegative(t *testing.T) {
	key := "TEST_ENV_INT_NEG_98765"
	if err := os.Setenv(key, "-5"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 10)
	if got != -5 {
		t.Errorf("expected -5, got %d", got)
	}
}
