package fcm

import (
	"context"
	"os"
	"testing"
)

func TestLoadCredentials_EnvJSON(t *testing.T) {
	t.Setenv("FCM_CREDENTIALS_JSON", `{"type":"service_account"}`)

	data, ok := loadCredentials()
	if !ok {
		t.Fatal("expected credentials from env var")
	}
	if string(data) != `{"type":"service_account"}` {
		t.Errorf("unexpected credential data: %s", string(data))
	}
}

func TestLoadCredentials_NoCredentials(t *testing.T) {
	t.Setenv("FCM_CREDENTIALS_JSON", "")
	t.Setenv("FCM_CREDENTIALS_PATH", "")

	_, ok := loadCredentials()
	if ok {
		t.Error("expected no credentials when env vars are unset")
	}
}

func TestLoadCredentials_FilePath(t *testing.T) {
	tmpFile := t.TempDir() + "/test_fcm_creds.json"
	if err := os.WriteFile(tmpFile, []byte(`{"type":"service_account","file":true}`), 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("FCM_CREDENTIALS_JSON", "")
	t.Setenv("FCM_CREDENTIALS_PATH", tmpFile)

	data, ok := loadCredentials()
	if !ok {
		t.Fatal("expected credentials from file path")
	}
	if string(data) != `{"type":"service_account","file":true}` {
		t.Errorf("unexpected credential data: %s", string(data))
	}
}

func TestLoadCredentials_FilePathMissing(t *testing.T) {
	t.Setenv("FCM_CREDENTIALS_JSON", "")
	t.Setenv("FCM_CREDENTIALS_PATH", "/nonexistent/path/creds.json")

	_, ok := loadCredentials()
	if ok {
		t.Error("expected no credentials when file doesn't exist")
	}
}

func TestSendPush_EmptyToken(t *testing.T) {
	SendPushWithData(context.Background(), "", "title", "body", nil)
}

func TestSendSilent_EmptyToken(t *testing.T) {
	SendSilent(context.Background(), "", map[string]string{"key": "val"})
}
