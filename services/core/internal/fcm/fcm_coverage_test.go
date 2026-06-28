package fcm

import (
	"context"
	"os"
	"testing"
)

func TestLoadCredentials_EnvJSON(t *testing.T) {
	os.Setenv("FCM_CREDENTIALS_JSON", `{"type":"service_account"}`)
	defer os.Unsetenv("FCM_CREDENTIALS_JSON")

	data, ok := loadCredentials()
	if !ok {
		t.Fatal("expected credentials from env var")
	}
	if string(data) != `{"type":"service_account"}` {
		t.Errorf("unexpected credential data: %s", string(data))
	}
}

func TestLoadCredentials_NoCredentials(t *testing.T) {
	os.Unsetenv("FCM_CREDENTIALS_JSON")
	os.Unsetenv("FCM_CREDENTIALS_PATH")

	_, ok := loadCredentials()
	if ok {
		t.Error("expected no credentials when env vars are unset")
	}
}

func TestLoadCredentials_FilePath(t *testing.T) {
	tmpFile := os.TempDir() + "/test_fcm_creds.json"
	os.WriteFile(tmpFile, []byte(`{"type":"service_account","file":true}`), 0644)
	defer os.Remove(tmpFile)

	os.Unsetenv("FCM_CREDENTIALS_JSON")
	os.Setenv("FCM_CREDENTIALS_PATH", tmpFile)
	defer os.Unsetenv("FCM_CREDENTIALS_PATH")

	data, ok := loadCredentials()
	if !ok {
		t.Fatal("expected credentials from file path")
	}
	if string(data) != `{"type":"service_account","file":true}` {
		t.Errorf("unexpected credential data: %s", string(data))
	}
}

func TestLoadCredentials_FilePathMissing(t *testing.T) {
	os.Unsetenv("FCM_CREDENTIALS_JSON")
	os.Setenv("FCM_CREDENTIALS_PATH", "/nonexistent/path/creds.json")
	defer os.Unsetenv("FCM_CREDENTIALS_PATH")

	_, ok := loadCredentials()
	if ok {
		t.Error("expected no credentials when file doesn't exist")
	}
}

func TestSendPush_EmptyToken(t *testing.T) {
	// Without a configured client, SendPush should return silently.
	// This tests the no-client path without needing real FCM credentials.
	SendPush(context.Background(), "", "title", "body")
}

func TestSendSilent_EmptyToken(t *testing.T) {
	SendSilent(context.Background(), "", map[string]string{"key": "val"})
}
