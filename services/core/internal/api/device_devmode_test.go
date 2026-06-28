package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"core/internal/security"

	"github.com/google/uuid"
)

func testDeviceToken(deviceUUID, secret string) string {
	return security.GenerateDeviceToken(deviceUUID, secret)
}

func TestHandleDevMode_MissingHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestHandleDevMode_InvalidToken(t *testing.T) {
	os.Setenv("SECRET_KEY", "test-secret")
	defer os.Unsetenv("SECRET_KEY")

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	req.Header.Set("X-Device-ID", "garbage")
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestHandleDevMode_InvalidUUIDInToken(t *testing.T) {
	os.Setenv("SECRET_KEY", "test-secret")
	defer os.Unsetenv("SECRET_KEY")

	// Valid HMAC signature but non-UUID device id
	tok := testDeviceToken("not-a-uuid", "test-secret")
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	req.Header.Set("X-Device-ID", tok)
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for non-UUID device id, got %d", w.Code)
	}
}

func TestHandleDevMode_BadJSON(t *testing.T) {
	os.Setenv("SECRET_KEY", "test-secret")
	defer os.Unsetenv("SECRET_KEY")

	devID := uuid.New().String()
	tok := testDeviceToken(devID, "test-secret")
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{bad`))
	req.Header.Set("X-Device-ID", tok)
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for bad json, got %d", w.Code)
	}
}

func TestHandleDevMode_EnableAndDisable(t *testing.T) {
	os.Setenv("SECRET_KEY", "test-secret")
	defer os.Unsetenv("SECRET_KEY")

	devID := uuid.New()
	tok := testDeviceToken(devID.String(), "test-secret")

	// Enable
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	req.Header.Set("X-Device-ID", tok)
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !IsDevMode(devID) {
		t.Error("dev mode should be active after enable")
	}

	// Disable
	req2 := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":false}`))
	req2.Header.Set("X-Device-ID", tok)
	w2 := httptest.NewRecorder()
	HandleDevMode(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}
	if IsDevMode(devID) {
		t.Error("dev mode should be inactive after disable")
	}
}

func TestSetDevMode_DirectToggle(t *testing.T) {
	devID := uuid.New()
	SetDevMode(devID, true)
	if !IsDevMode(devID) {
		t.Error("SetDevMode(true) should make IsDevMode true")
	}
	SetDevMode(devID, false)
	if IsDevMode(devID) {
		t.Error("SetDevMode(false) should make IsDevMode false")
	}
}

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
