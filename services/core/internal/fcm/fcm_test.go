package fcm

import (
	"context"
	"os"
	"sync"
	"testing"
)

// resetOnce resets the package-level initOnce and msgClient so each test that
// exercises ensureClient() starts from a clean slate.
func resetOnce() {
	initOnce = sync.Once{}
	msgClient = nil
}

// clearCredEnvs unsets both credential env vars.
func clearCredEnvs(t *testing.T) {
	t.Helper()
	_ = os.Unsetenv("FCM_CREDENTIALS_JSON")
	_ = os.Unsetenv("FCM_CREDENTIALS_PATH")
}

// TestLoadCredentials_FromEnv verifies that FCM_CREDENTIALS_JSON takes priority
// and its value is returned verbatim as bytes.
func TestLoadCredentials_FromEnv(t *testing.T) {
	clearCredEnvs(t)
	t.Cleanup(func() { clearCredEnvs(t) })

	want := `{"type":"service_account"}`
	t.Setenv("FCM_CREDENTIALS_JSON", want)

	got, ok := loadCredentials()
	if !ok {
		t.Fatal("expected ok=true, got false")
	}
	if string(got) != want {
		t.Fatalf("expected %q, got %q", want, string(got))
	}
}

// TestLoadCredentials_FromPath verifies that FCM_CREDENTIALS_PATH is read
// when FCM_CREDENTIALS_JSON is absent.
func TestLoadCredentials_FromPath(t *testing.T) {
	clearCredEnvs(t)
	t.Cleanup(func() { clearCredEnvs(t) })

	want := `{"type":"service_account","project_id":"test"}`

	tmp, err := os.CreateTemp("", "fcm-creds-*.json")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.WriteString(want); err != nil {
		t.Fatalf("failed to write temp file: %v", err)
	}
	_ = tmp.Close()

	t.Setenv("FCM_CREDENTIALS_PATH", tmp.Name())

	got, ok := loadCredentials()
	if !ok {
		t.Fatal("expected ok=true, got false")
	}
	if string(got) != want {
		t.Fatalf("expected %q, got %q", want, string(got))
	}
}

// TestLoadCredentials_None verifies that when neither env var is set,
// loadCredentials returns ok=false.
func TestLoadCredentials_None(t *testing.T) {
	clearCredEnvs(t)
	t.Cleanup(func() { clearCredEnvs(t) })

	_, ok := loadCredentials()
	if ok {
		t.Fatal("expected ok=false when no credentials are configured")
	}
}

// TestLoadCredentials_BadPath verifies that a non-existent path causes ok=false.
func TestLoadCredentials_BadPath(t *testing.T) {
	clearCredEnvs(t)
	t.Cleanup(func() { clearCredEnvs(t) })

	t.Setenv("FCM_CREDENTIALS_PATH", "/nonexistent/path/to/creds.json")

	_, ok := loadCredentials()
	if ok {
		t.Fatal("expected ok=false for a non-existent credentials path")
	}
}

// TestSendPush_NoClient ensures SendPush returns gracefully (no panic)
// when no credentials are configured and the messaging client is nil.
func TestSendPush_NoClient(t *testing.T) {
	clearCredEnvs(t)
	resetOnce()
	t.Cleanup(func() {
		clearCredEnvs(t)
		resetOnce()
	})

	// Should not panic; client is nil → early return.
	SendPush(context.Background(), "device-token-123", "Hello", "World")
}

// TestSendSilent_NoClient ensures SendSilent returns gracefully (no panic)
// when no credentials are configured and the messaging client is nil.
func TestSendSilent_NoClient(t *testing.T) {
	clearCredEnvs(t)
	resetOnce()
	t.Cleanup(func() {
		clearCredEnvs(t)
		resetOnce()
	})

	data := map[string]string{"key": "value"}
	// Should not panic; client is nil → early return.
	SendSilent(context.Background(), "device-token-456", data)
}
