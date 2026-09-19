package fcm

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"firebase.google.com/go/messaging"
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

func TestFirebaseConfigFromCredentialsUsesServiceAccountProject(t *testing.T) {
	config, err := firebaseConfigFromCredentials(
		[]byte(`{"type":"service_account","project_id":" vidi-day2 "}`),
	)
	if err != nil {
		t.Fatalf("firebaseConfigFromCredentials returned error: %v", err)
	}
	if config.ProjectID != "vidi-day2" {
		t.Fatalf("unexpected Firebase project ID %q", config.ProjectID)
	}
}

func TestFirebaseConfigFromCredentialsRejectsMissingProject(t *testing.T) {
	_, err := firebaseConfigFromCredentials([]byte(`{"type":"service_account"}`))
	if err == nil {
		t.Fatal("expected credentials without project_id to fail")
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
	SendPushWithData(context.Background(), "device-token-123", "Hello", "World", nil)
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

func TestCommandMessageUsesHighPriorityAndroidDelivery(t *testing.T) {
	data := map[string]string{"action": "lock"}
	msg := commandMessage("device-token", data)
	data["action"] = "unlock"

	if msg.Token != "device-token" {
		t.Fatalf("unexpected token %q", msg.Token)
	}
	if msg.Android == nil || msg.Android.Priority != "high" {
		t.Fatalf("expected high-priority Android config, got %#v", msg.Android)
	}
	if msg.Data["action"] != "lock" {
		t.Fatalf("command payload was not copied: %#v", msg.Data)
	}
}

func TestSendCommandPropagatesFirebaseError(t *testing.T) {
	sentErr := errors.New("firebase rejected command")
	oldSend := sendCommandMessage
	sendCommandMessage = func(_ context.Context, msg *messaging.Message) (string, error) {
		if msg.Android == nil || msg.Android.Priority != "high" {
			t.Fatalf("command was not high priority: %#v", msg.Android)
		}
		return "", sentErr
	}
	t.Cleanup(func() { sendCommandMessage = oldSend })

	err := SendCommand(context.Background(), "device-token", map[string]string{"action": "lock"})
	if !errors.Is(err, sentErr) {
		t.Fatalf("expected Firebase error, got %v", err)
	}
}

func TestSendCommandRejectsMissingToken(t *testing.T) {
	err := SendCommand(context.Background(), "", map[string]string{"action": "unlock"})
	if !errors.Is(err, ErrCommandTokenMissing) {
		t.Fatalf("expected missing-token error, got %v", err)
	}
}

func TestOrdinaryCheckinNudgeIsContentFreeNormalPriorityAndExpiring(t *testing.T) {
	old := sendCommandMessage
	defer func() { sendCommandMessage = old }()
	sendCommandMessage = func(_ context.Context, msg *messaging.Message) (string, error) {
		if len(msg.Data) != 1 || msg.Data["action"] != "checkin" || msg.Android.Priority != "normal" ||
			msg.Android.TTL == nil || msg.Android.TTL.Seconds() != 300 {
			t.Fatalf("unsafe nudge: %+v", msg)
		}
		return "delivered", nil
	}
	if err := SendCheckinNudge(context.Background(), "device"); err != nil {
		t.Fatal(err)
	}
}

func TestTeacherDNSRetryNudgePriorityAndContent(t *testing.T) {
	old := sendCommandMessage
	t.Cleanup(func() { sendCommandMessage = old })
	sendCommandMessage = func(_ context.Context, msg *messaging.Message) (string, error) {
		if msg.Android.Priority != "high" || len(msg.Data) != 1 ||
			msg.Data["action"] != "dns_retry_checkin" || msg.Notification != nil ||
			msg.Android.TTL == nil || msg.Android.TTL.Seconds() != 300 {
			t.Fatalf("invalid DNS retry nudge: %+v", msg)
		}
		return "delivered", nil
	}
	if err := SendDNSRetryNudge(context.Background(), "device"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(SendDNSRetryNudge(context.Background(), ""), ErrCommandTokenMissing) {
		t.Fatal("missing token accepted")
	}
	sentErr := errors.New("delivery rejected")
	sendCommandMessage = func(context.Context, *messaging.Message) (string, error) { return "", sentErr }
	if !errors.Is(SendDNSRetryNudge(context.Background(), "device"), sentErr) {
		t.Fatal("provider error lost")
	}
}

func TestTeacherVPNRecoveryNudgePriorityAndContent(t *testing.T) {
	old := sendCommandMessage
	t.Cleanup(func() { sendCommandMessage = old })
	for _, visible := range []bool{true, false} {
		sendCommandMessage = func(_ context.Context, msg *messaging.Message) (string, error) {
			priority, action := "normal", "checkin"
			if visible {
				priority, action = "high", "vpn_recovery_checkin"
			}
			if msg.Android.Priority != priority || len(msg.Data) != 1 || msg.Data["action"] != action || msg.Notification != nil ||
				msg.Android.TTL == nil || msg.Android.TTL.Seconds() != 300 {
				t.Fatalf("invalid teacher nudge: %+v", msg)
			}
			return "delivered", nil
		}
		if err := SendVPNRecoveryNudge(context.Background(), "device", visible); err != nil {
			t.Fatal(err)
		}
	}
	if !errors.Is(SendVPNRecoveryNudge(context.Background(), "", true), ErrCommandTokenMissing) {
		t.Fatal("missing token accepted")
	}
	sentErr := errors.New("delivery rejected")
	sendCommandMessage = func(context.Context, *messaging.Message) (string, error) { return "", sentErr }
	if !errors.Is(SendVPNRecoveryNudge(context.Background(), "device", true), sentErr) {
		t.Fatal("provider error lost")
	}
}
