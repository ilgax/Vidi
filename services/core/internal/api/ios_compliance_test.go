package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func testComplianceKeys(t *testing.T) complianceKeys {
	t.Helper()
	t.Setenv("IOS_COMPLIANCE_ACTIVE_KEY", "v1")
	t.Setenv("IOS_COMPLIANCE_KEYS", `{"v1":"`+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))+`"}`)
	keys, err := loadComplianceKeys()
	require.NoError(t, err)
	return keys
}

func TestIOSComplianceSchedulingAndSecrets(t *testing.T) {
	keys := testComplianceKeys(t)
	device, generation := uuid.New(), uuid.New()
	encrypted, fingerprint, err := keys.seal(device, generation)
	require.NoError(t, err)
	seed, err := keys.open(device, generation, "v1", encrypted)
	require.NoError(t, err)
	require.Len(t, seed, 32)
	require.Len(t, fingerprint, 16)
	reloaded, err := loadComplianceKeys()
	require.NoError(t, err)
	again, err := reloaded.open(device, generation, "v1", encrypted)
	require.NoError(t, err)
	require.Equal(t, seed, again)
	_, err = keys.open(device, uuid.New(), "v1", encrypted)
	require.Error(t, err)
	encrypted[len(encrypted)-1] ^= 1
	_, err = keys.open(device, generation, "v1", encrypted)
	require.Error(t, err)
	seed = bytes.Repeat([]byte{5}, 32)
	again = append([]byte(nil), seed...)
	generation = uuid.MustParse("00000000-0000-0000-0000-000000000001")
	nearTwoHours := false
	for hour := int64(490000); hour < 492000; hour++ {
		slot := complianceSlot(seed, generation, hour)
		require.Equal(t, slot, complianceSlot(again, generation, hour))
		require.Equal(t, hour, slot.Unix()/3600)
		require.Equal(t, time.UTC, slot.Location())
		gap := complianceSlot(seed, generation, hour+1).Sub(slot)
		require.Less(t, gap, 2*time.Hour)
		if gap > 115*time.Minute {
			nearTwoHours = true
		}
	}
	require.True(t, nearTwoHours, "fixed-seed sequence demonstrates the documented clock-hour gap")
	due := time.Date(2026, 9, 8, 23, 59, 59, 0, time.UTC)
	require.False(t, complianceOverdue(&due, due.Add(complianceGrace-time.Second)))
	require.True(t, complianceOverdue(&due, due.Add(complianceGrace)))
	require.False(t, complianceOverdue(nil, due.Add(10*time.Hour)))
	t.Setenv("IOS_COMPLIANCE_KEYS", "")
	_, err = loadComplianceKeys()
	require.Error(t, err)
}

func TestIOSComplianceCommandAndResponseValidation(t *testing.T) {
	require.False(t, complianceCanProveAbsence("device", "com.apple.mobilesafari", "17.6"))
	require.False(t, complianceCanProveAbsence("device", "com.apple.mobilesafari", ""))
	require.True(t, complianceCanProveAbsence("device", "com.apple.mobilesafari", "26.0"))
	require.True(t, complianceCanProveAbsence("device", "com.example.app", "17.6"))
	require.False(t, complianceCanProveAbsence("limited", "com.example.app", "26.0"))
	body, err := IOSAppComplianceCommandPlist([]string{"com.roblox.RobloxMobile", "com.vendor.3dapp"})
	require.NoError(t, err)
	var root map[string]any
	require.NoError(t, plistUnmarshal(body, &root))
	command := root["Command"].(map[string]any)
	require.Equal(t, "InstalledApplicationList", command["RequestType"])
	require.NotContains(t, command, "ManagedAppsOnly")
	require.Equal(t, []any{"Identifier", "Name", "Installing", "AppStoreVendable", "DistributorIdentifier", "AdHocCodeSigned", "BetaApp"}, command["Items"])
	require.Len(t, command["Identifiers"], 2)
	for _, ids := range [][]string{nil, {}, {"Roblox"}, {"com.app", "com.app"}, {"com.app\nother"}} {
		_, err = IOSAppComplianceCommandPlist(ids)
		require.Error(t, err)
	}
	scope := map[string]string{"com.roblox.RobloxMobile": "Roblox"}
	report := commandReport{InstalledAppsPresent: true, InstalledApps: []reportedApp{{Identifier: "com.roblox.RobloxMobile"}}}
	result, err := complianceReport(report, scope)
	require.NoError(t, err)
	require.Equal(t, complianceEvidence{Name: "Roblox", Observation: "present"}, result["com.roblox.RobloxMobile"])
	report.InstalledApps[0].Installing = true
	result, err = complianceReport(report, scope)
	require.NoError(t, err)
	require.Equal(t, "installing", result["com.roblox.RobloxMobile"].Observation)
	report.InstalledApps = nil
	result, err = complianceReport(report, scope)
	require.NoError(t, err)
	require.Equal(t, "absent", result["com.roblox.RobloxMobile"].Observation)
	report.InstalledAppsPresent = false
	_, err = complianceReport(report, scope)
	require.Error(t, err)
	report.InstalledAppsPresent = true
	report.InstalledApps = []reportedApp{{Name: "Roblox"}}
	_, err = complianceReport(report, scope)
	require.Error(t, err)
	report.InstalledApps = []reportedApp{{Identifier: "com.other.app"}}
	_, err = complianceReport(report, scope)
	require.Error(t, err)
	require.Error(t, ackFollowUp(context.Background(), mdmCommandRow{Purpose: CommandPurposeIOSAppCompliance, RequestType: "InstalledApplicationList"}, commandReport{}))
}

func TestIOSComplianceCatalogProjectionAndSecretAuthorization(t *testing.T) {
	c := incidentCatalog[iosComplianceIncident]
	require.True(t, c.Wired)
	require.True(t, c.ScheduleAware)
	require.False(t, c.Absence)
	require.False(t, c.Push)
	require.False(t, c.Tamper)
	require.Zero(t, c.Stability)
	severity, attention := incidentDecision(c, 24*time.Hour, true, false, 500)
	require.Equal(t, "warning", severity)
	require.True(t, attention)
	for _, kind := range []string{"vpn_offline", "dns_degraded", "device_offline", "dns_missing"} {
		require.Equal(t, 300, incidentCatalog[kind].Stability)
	}
	raw, err := json.Marshal(map[string]any{"app_compliance": map[string]any{"bundle_id": "com.roblox.RobloxMobile", "display_name": "Roblox", "seed": "forbidden", "future_slots": []string{"forbidden"}}, "raw": "forbidden", "seed": "forbidden"})
	require.NoError(t, err)
	i := Incident{Type: iosComplianceIncident, Details: raw}
	presentIncident(&i, false)
	projected, err := json.Marshal(i)
	require.NoError(t, err)
	require.Contains(t, string(projected), "Roblox")
	require.NotContains(t, string(projected), "forbidden")
	developer := uuid.New()
	for _, identity := range []teacherCtx{
		{Role: "teacher", ID: developer, ActorRole: "teacher", ActorID: developer},
		{Role: "teacher", ID: uuid.New(), ActorRole: "dev", ActorID: developer},
		{Role: "dev", ID: uuid.New(), ActorRole: "dev", ActorID: developer},
		{},
	} {
		request := httptest.NewRequest("POST", "/api/teacher/devices/"+uuid.NewString()+"/ios/compliance/secret", strings.NewReader(`{"confirmed":true,"action":"reveal"}`))
		request = request.WithContext(context.WithValue(request.Context(), ctxTeacherKey{}, identity))
		response := httptest.NewRecorder()
		HandleIOSComplianceSecret(response, request)
		require.Equal(t, 403, response.Code)
	}
}

func TestIOSComplianceSecretOriginAndRateLimit(t *testing.T) {
	developer := uuid.New()
	request := httptest.NewRequest("POST", "/api/teacher/devices/"+uuid.NewString()+"/ios/compliance/secret", strings.NewReader(`{"confirmed":true,"action":"reveal"}`))
	request = request.WithContext(context.WithValue(request.Context(), ctxTeacherKey{}, teacherCtx{ID: developer, Role: "dev", ActorID: developer, ActorRole: "dev"}))
	request.Header.Set("Origin", "https://untrusted.example")
	response := httptest.NewRecorder()
	HandleIOSComplianceSecret(response, request)
	require.Equal(t, 403, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	handler := RateLimitIOSComplianceSecret(NewIPRateLimiter(0, 1))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, 204, response.Code)
	request.RemoteAddr = "192.0.2.2:4567"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, 429, response.Code)
}
