package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestClassifyAndroidAppVersion(t *testing.T) {
	latest := int64(10609)
	settings := &androidUpdatePolicySettings{LatestVersionCode: &latest, MinimumVersionCode: 10607}
	cases := []struct {
		name     string
		code     int64
		settings *androidUpdatePolicySettings
		want     string
	}{
		{"current", 10609, settings, "current"},
		{"newer than advertised", 10610, settings, "current"},
		{"between minimum and latest", 10608, settings, "current"},
		{"below minimum", 10606, settings, "required"},
		{"not reported", 0, settings, "unknown"},
		{"no policy", 10606, nil, "unknown"},
		{"no published release", 10606, &androidUpdatePolicySettings{}, "unknown"},
		{"minimum disabled", 10606, &androidUpdatePolicySettings{LatestVersionCode: &latest}, "current"},
	}
	for _, tc := range cases {
		if got := classifyAndroidAppVersion(tc.code, tc.settings); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAttachAndroidAppUpdate(t *testing.T) {
	latest := int64(10609)
	release := "v1.6.9"
	settings := &androidUpdatePolicySettings{LatestRelease: &release, LatestVersionCode: &latest, MinimumVersionCode: 10609}

	d := &deviceResponse{Platform: "android", ProtectionHealth: &ProtectionHealth{
		VPNRecovery: &VPNRecoveryHealth{AppVersion: "1.6.7", VersionCode: 10607},
	}}
	attachAndroidAppUpdate(d, settings)
	if d.AppUpdate == nil || d.AppUpdate.Version != "1.6.7" || d.AppUpdate.Status != "required" ||
		d.AppUpdate.LatestRelease == nil || *d.AppUpdate.LatestRelease != "v1.6.9" {
		t.Fatalf("unexpected app update: %+v", d.AppUpdate)
	}

	fallback := &deviceResponse{Platform: "android", Integrity: &DeviceIntegrityDetail{VersionCode: 10609}}
	attachAndroidAppUpdate(fallback, settings)
	if fallback.AppUpdate == nil || fallback.AppUpdate.VersionCode != 10609 || fallback.AppUpdate.Status != "current" {
		t.Fatalf("integrity fallback not used: %+v", fallback.AppUpdate)
	}

	now := time.Now()
	legacy := &deviceResponse{Platform: "android", LastManagementCheckin: &now}
	attachAndroidAppUpdate(legacy, settings)
	if legacy.AppUpdate == nil || legacy.AppUpdate.Status != "required" {
		t.Fatalf("a checked-in build without version reporting must be flagged: %+v", legacy.AppUpdate)
	}

	fresh := &deviceResponse{Platform: "android"}
	attachAndroidAppUpdate(fresh, settings)
	if fresh.AppUpdate == nil || fresh.AppUpdate.Status != "unknown" {
		t.Fatalf("a device that never checked in must stay unknown: %+v", fresh.AppUpdate)
	}

	ios := &deviceResponse{Platform: "ios"}
	attachAndroidAppUpdate(ios, settings)
	if ios.AppUpdate != nil {
		t.Fatal("iOS devices must not carry Android app update state")
	}
}

func TestTeacherPayloadHidesAppBuild(t *testing.T) {
	payload := map[string]any{
		"platform": "android",
		"app_update": map[string]any{
			"version": "1.6.7", "version_code": 10607, "latest_release": "v1.6.9",
			"latest_version_code": 10609, "status": "required",
		},
		"protection_health": map[string]any{
			"vpn_recovery": map[string]any{"app_version": "1.6.7", "version_code": 10607, "tunnel_active": true},
		},
	}
	scrubbed := scrubDeviceInternals(payload).(map[string]any)
	update := scrubbed["app_update"].(map[string]any)
	if len(update) != 1 || update["status"] != "outdated" {
		t.Fatalf("teacher app_update leaks detail: %v", update)
	}
	recovery := scrubbed["protection_health"].(map[string]any)["vpn_recovery"].(map[string]any)
	if _, ok := recovery["app_version"]; ok {
		t.Fatalf("teacher vpn_recovery leaks app version: %v", recovery)
	}
	if _, ok := recovery["version_code"]; ok {
		t.Fatalf("teacher vpn_recovery leaks version code: %v", recovery)
	}
}

func TestSetUpdateRestrictionRequiresDev(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"restricted":true}`)), "id", uuid.NewString()),
		teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherSetUpdateRestriction(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("teacher got %d, want 403", rec.Code)
	}
}
