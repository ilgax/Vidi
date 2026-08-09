package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func clearUpdatePolicyEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ANDROID_LATEST_VERSION_CODE", "")
	t.Setenv("ANDROID_MINIMUM_VERSION_CODE", "")
}

func TestLoadAndroidUpdatePolicyUnsetIsDisabled(t *testing.T) {
	clearUpdatePolicyEnv(t)
	policy, err := loadAndroidUpdatePolicy()
	if err != nil {
		t.Fatalf("loadAndroidUpdatePolicy returned error: %v", err)
	}
	if policy != nil {
		t.Fatalf("unset policy = %#v, want nil", policy)
	}
}

func TestLoadAndroidUpdatePolicyLatestOnlyUsesSafeMinimum(t *testing.T) {
	clearUpdatePolicyEnv(t)
	t.Setenv("ANDROID_LATEST_VERSION_CODE", "1026")

	policy, err := loadAndroidUpdatePolicy()
	if err != nil {
		t.Fatalf("loadAndroidUpdatePolicy returned error: %v", err)
	}
	if policy == nil || policy.LatestVersionCode != 1026 || policy.MinimumVersionCode != 0 {
		t.Fatalf("latest-only policy = %#v, want latest=1026 minimum=0", policy)
	}
}

func TestLoadAndroidUpdatePolicyRejectsMalformedAndReversedValues(t *testing.T) {
	clearUpdatePolicyEnv(t)
	t.Setenv("ANDROID_LATEST_VERSION_CODE", "not-a-version")
	if _, err := loadAndroidUpdatePolicy(); err == nil {
		t.Fatal("malformed latest version was accepted")
	}

	t.Setenv("ANDROID_LATEST_VERSION_CODE", "1025")
	t.Setenv("ANDROID_MINIMUM_VERSION_CODE", "1026")
	if _, err := loadAndroidUpdatePolicy(); err == nil {
		t.Fatal("minimum > latest was accepted")
	}
}

func TestHandleDeviceUpdatePolicyUsesDeviceAuthentication(t *testing.T) {
	withSecrets(t)
	clearUpdatePolicyEnv(t)
	t.Setenv("ANDROID_LATEST_VERSION_CODE", "1026")
	t.Setenv("ANDROID_MINIMUM_VERSION_CODE", "1025")

	request := authRequest(http.MethodGet, "/api/device/update-policy", "", uuid.New())
	recorder := httptest.NewRecorder()
	HandleDeviceUpdatePolicy(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", recorder.Header().Get("Cache-Control"))
	}
	var envelope struct {
		Data androidUpdatePolicy `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if envelope.Data.LatestVersionCode != 1026 || envelope.Data.MinimumVersionCode != 1025 {
		t.Fatalf("response = %#v", envelope.Data)
	}
}

func TestHandleDeviceUpdatePolicyRejectsMissingAuthentication(t *testing.T) {
	withSecrets(t)
	request := httptest.NewRequest(http.MethodGet, "/api/device/update-policy", nil)
	recorder := httptest.NewRecorder()
	HandleDeviceUpdatePolicy(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}
