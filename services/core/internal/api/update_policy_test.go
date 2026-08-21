package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func androidPolicySettingsScan(latestRelease, latestVersion, minimumVersion string) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*string) = latestRelease
		*dest[1].(*string) = latestVersion
		*dest[2].(*string) = minimumVersion
		return nil
	}
}

func setAndroidPolicyDB(t *testing.T, scan func(...any) error, exec func(context.Context, string, ...any) (pgconn.CommandTag, error)) {
	t.Helper()
	old := db.Pool
	db.Pool = &MockDB{queryRowScanFn: scan, ExecFunc: exec}
	t.Cleanup(func() { db.Pool = old })
}

func TestLoadAndroidUpdatePolicyReadsLatestAndMinimumFromSystemSettings(t *testing.T) {
	setAndroidPolicyDB(t, androidPolicySettingsScan(`"v1.2.3"`, "1203", "1201"), nil)

	policy, err := loadAndroidUpdatePolicy()
	if err != nil {
		t.Fatalf("loadAndroidUpdatePolicy returned error: %v", err)
	}
	if policy == nil || policy.LatestVersionCode != 1203 || policy.MinimumVersionCode != 1201 {
		t.Fatalf("policy = %#v, want latest=1203 minimum=1201", policy)
	}
}

func TestLoadAndroidUpdatePolicyDefaultsMinimumToZero(t *testing.T) {
	setAndroidPolicyDB(t, androidPolicySettingsScan(`"v1.2.3"`, "1203", ""), nil)

	policy, err := loadAndroidUpdatePolicy()
	if err != nil {
		t.Fatalf("loadAndroidUpdatePolicy returned error: %v", err)
	}
	if policy == nil || policy.LatestVersionCode != 1203 || policy.MinimumVersionCode != 0 {
		t.Fatalf("policy = %#v, want latest=1203 minimum=0", policy)
	}
}

func TestLoadAndroidUpdatePolicyWithoutLatestIsDisabled(t *testing.T) {
	setAndroidPolicyDB(t, androidPolicySettingsScan("", "", ""), nil)

	policy, err := loadAndroidUpdatePolicy()
	if err != nil {
		t.Fatalf("loadAndroidUpdatePolicy returned error: %v", err)
	}
	if policy != nil {
		t.Fatalf("policy = %#v, want nil", policy)
	}
}

func TestLoadAndroidUpdatePolicyRejectsMalformedOrReversedSettings(t *testing.T) {
	for name, scan := range map[string]func(...any) error{
		"malformed latest":       androidPolicySettingsScan(`"v1.2.3"`, `"not-a-number"`, "1201"),
		"malformed minimum":      androidPolicySettingsScan(`"v1.2.3"`, "1203", `"1201"`),
		"minimum above latest":   androidPolicySettingsScan(`"v1.2.3"`, "1203", "1300"),
		"minimum without latest": androidPolicySettingsScan("", "", "1201"),
	} {
		t.Run(name, func(t *testing.T) {
			setAndroidPolicyDB(t, scan, nil)
			if policy, err := loadAndroidUpdatePolicy(); err == nil || policy != nil {
				t.Fatalf("policy=%#v err=%v, want a safe invalid-policy error", policy, err)
			}
		})
	}
}

func TestHandleDeviceUpdatePolicyReadsRuntimeSettings(t *testing.T) {
	t.Setenv("SECRET_KEY", testSecret)
	deviceID := uuid.New()
	setAndroidPolicyDB(t, androidPolicySettingsScan(`"v1.2.3"`, "1203", "1201"), nil)

	recorder := httptest.NewRecorder()
	HandleDeviceUpdatePolicy(recorder, authRequest(http.MethodGet, "/api/device/update-policy", "", deviceID))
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
	if envelope.Data.LatestVersionCode != 1203 || envelope.Data.MinimumVersionCode != 1201 {
		t.Fatalf("response = %#v, want latest=1203 minimum=1201", envelope.Data)
	}
}

func TestHandleDeviceUpdatePolicyInvalidSettingsReturnNoPolicy(t *testing.T) {
	t.Setenv("SECRET_KEY", testSecret)
	setAndroidPolicyDB(t, androidPolicySettingsScan(`"v1.2.3"`, "1203", "1300"), nil)

	recorder := httptest.NewRecorder()
	HandleDeviceUpdatePolicy(recorder, authRequest(http.MethodGet, "/api/device/update-policy", "", uuid.New()))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if strings.TrimSpace(recorder.Body.String()) != `{"data":null}` {
		t.Fatalf("response = %q, want a disabled policy", recorder.Body.String())
	}
}

func TestHandleDeviceUpdatePolicyRejectsMissingAuthentication(t *testing.T) {
	t.Setenv("SECRET_KEY", testSecret)
	recorder := httptest.NewRecorder()
	HandleDeviceUpdatePolicy(recorder, httptest.NewRequest(http.MethodGet, "/api/device/update-policy", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}
