package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveAppBlockPolicyUsesMostSpecificNonInheritedRulePerField(t *testing.T) {
	studentID := uuid.New()
	deviceID := uuid.New()
	records := []appBlockRuleRecord{
		{PackageName: "com.example.app", RuleType: appBlockAlways, Mode: appBlockConfigured, Level: 1},
		{PackageName: "com.example.app", RuleType: appBlockAlways, Mode: appBlockDisabled, StudentID: &studentID, Level: 2},
		{PackageName: "com.example.app", RuleType: appBlockDaily, Mode: appBlockConfigured, Config: map[string]any{"limit_minutes": float64(30)}, Level: 2, StudentID: &studentID},
		{PackageName: "com.example.app", RuleType: appBlockDaily, Mode: appBlockInherited, Level: 3, DeviceID: &deviceID, StudentID: &studentID},
		{PackageName: "com.example.app", RuleType: appBlockWeekly, Mode: appBlockConfigured, Config: map[string]any{"limit_minutes": float64(120)}, Level: 3, DeviceID: &deviceID, StudentID: &studentID},
	}
	policy := resolveAppBlockPolicy(12, "Europe/Istanbul", records)
	if len(policy.Apps) != 1 {
		t.Fatalf("expected one app, got %d", len(policy.Apps))
	}
	app := policy.Apps[0]
	if app.AlwaysBlock {
		t.Fatal("student disabled rule must override teacher always-block rule")
	}
	if app.DailyAllowanceMS == nil || *app.DailyAllowanceMS != 30*60*1000 {
		t.Fatalf("expected inherited daily allowance, got %#v", app.DailyAllowanceMS)
	}
	if app.WeeklyAllowanceMS == nil || *app.WeeklyAllowanceMS != 120*60*1000 {
		t.Fatalf("expected device weekly allowance, got %#v", app.WeeklyAllowanceMS)
	}
}

func TestValidateAppBlockRuleRequestNormalizesCurfewAndRejectsProtectedPackage(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	body := appBlockRuleRequest{
		PackageName: "com.example.app",
		RuleType:    appBlockCurfew,
		Mode:        appBlockConfigured,
		Config:      json.RawMessage(`{"start":"22:00","end":"07:00","days":[4,1,0]}`),
	}
	packageName, config, err := validateAppBlockRuleRequest(body, now)
	if err != nil || packageName != "com.example.app" {
		t.Fatalf("curfew should be accepted: package=%q err=%v", packageName, err)
	}
	if got := config["days"].([]any); len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 4 {
		t.Fatalf("curfew days were not normalized: %#v", got)
	}
	if _, _, err := validateAppBlockRuleRequest(appBlockRuleRequest{
		PackageName: "com.android.settings",
		RuleType:    appBlockAlways,
		Mode:        appBlockConfigured,
	}, now); err == nil {
		t.Fatal("protected package must be rejected")
	}
	if _, _, err := validateAppBlockRuleRequest(appBlockRuleRequest{
		PackageName: "com.vidi.android",
		RuleType:    appBlockAlways,
		Mode:        appBlockConfigured,
	}, now); err == nil {
		t.Fatal("Vidi package must be rejected")
	}
	if _, _, err := validateAppBlockRuleRequest(appBlockRuleRequest{
		PackageName: "com.android.recovery",
		RuleType:    appBlockAlways,
		Mode:        appBlockConfigured,
	}, now); err == nil {
		t.Fatal("recovery package must be rejected")
	}
}

func TestValidateAppBlockAttemptsRejectsStaleAndDuplicateClientEvents(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	base := AppBlockAttempt{
		ClientEventID: uuid.NewString(),
		PackageName:   "com.example.app",
		AttemptedAt:   now,
		Reason:        "curfew",
	}
	duplicate := base
	if err := validateAppBlockAttempts([]AppBlockAttempt{base, duplicate}, now); err == nil {
		t.Fatal("duplicate client event IDs must be rejected")
	}
	stale := base
	stale.ClientEventID = uuid.NewString()
	stale.AttemptedAt = now.Add(-appBlockAttemptAge - time.Second)
	if err := validateAppBlockAttempts([]AppBlockAttempt{stale}, now); err == nil {
		t.Fatal("stale attempts must be rejected")
	}
}

func TestClassifyAppBlockAttemptsKeepsValidEventsWhenOneIsInvalid(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	validID := uuid.NewString()
	invalidID := uuid.NewString()
	valid, rejected := classifyAppBlockAttempts([]AppBlockAttempt{
		{ClientEventID: validID, PackageName: "com.example.app", AttemptedAt: now, Reason: " curfew "},
		{ClientEventID: invalidID, PackageName: "com.android.settings", AttemptedAt: now, Reason: "always_blocked"},
	}, now)
	if len(valid) != 1 || valid[0].ClientEventID != validID {
		t.Fatalf("valid attempt was not retained: %#v", valid)
	}
	if len(rejected) != 1 || rejected[0] != invalidID {
		t.Fatalf("invalid attempt was not rejected: %#v", rejected)
	}
	if valid[0].Reason != "curfew" {
		t.Fatalf("valid reason was not normalized: %q", valid[0].Reason)
	}
}

func TestValidateAppBlockRuleRequestCalculatesTemporaryExpiryFromDuration(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	duration := int64(30)
	packageName, config, err := validateAppBlockRuleRequest(appBlockRuleRequest{
		PackageName:              "com.example.app",
		RuleType:                 appBlockTemporary,
		Mode:                     appBlockConfigured,
		TemporaryDurationMinutes: &duration,
	}, now)
	if err != nil || packageName != "com.example.app" {
		t.Fatalf("temporary duration should be accepted: package=%q err=%v", packageName, err)
	}
	if got := config["expires_at"]; got != "2026-01-01T10:30:00Z" {
		t.Fatalf("expected server-calculated expiry, got %#v", got)
	}
	for _, invalid := range []int64{0, -1, appBlockMaxDuration + 1} {
		invalidDuration := invalid
		if _, _, err := validateAppBlockRuleRequest(appBlockRuleRequest{
			PackageName:              "com.example.app",
			RuleType:                 appBlockTemporary,
			Mode:                     appBlockConfigured,
			TemporaryDurationMinutes: &invalidDuration,
		}, now); err == nil {
			t.Fatalf("duration %d must be rejected", invalid)
		}
	}
	if _, _, err := validateAppBlockRuleRequest(appBlockRuleRequest{
		PackageName: "com.example.app",
		RuleType:    appBlockTemporary,
		Mode:        appBlockConfigured,
		Config:      json.RawMessage(`{"expires_at":"2026-01-01T10:30:00Z"}`),
	}, now); err == nil {
		t.Fatal("temporary blocks must use a duration rather than a client timestamp")
	}
}

func TestValidateAppBlockRuleRequest_SeparatesIOSBundleIDsAndPhaseOneRules(t *testing.T) {
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	t.Setenv("IOS_NATIVE_APP_BUNDLE_ID", "com.vidi.native")
	duration := int64(30)
	identifier, config, err := validateAppBlockRuleRequest(appBlockRuleRequest{
		Platform:                 appBlockIOS,
		PackageName:              "com.example.iosapp",
		RuleType:                 appBlockTemporary,
		Mode:                     appBlockConfigured,
		TemporaryDurationMinutes: &duration,
	}, now)
	require.NoError(t, err)
	assert.Equal(t, "com.example.iosapp", identifier)
	assert.Equal(t, "2026-08-14T10:30:00Z", config["expires_at"])

	_, _, err = validateAppBlockRuleRequest(appBlockRuleRequest{
		Platform:    appBlockIOS,
		PackageName: "com.example.iosapp",
		RuleType:    appBlockDaily,
		Mode:        appBlockConfigured,
		Config:      json.RawMessage(`{"limit_minutes":30}`),
	}, now)
	assert.Error(t, err)

	_, _, err = validateAppBlockRuleRequest(appBlockRuleRequest{
		Platform:    appBlockAndroid,
		PackageName: "com.example.iosapp",
		RuleType:    appBlockAlways,
		Mode:        appBlockConfigured,
	}, now)
	assert.NoError(t, err)
	assert.Equal(t, []string{appBlockAlways, appBlockTemporary}, appBlockSupportedRuleTypes(appBlockIOS))
	for _, protected := range []string{"dev.ilgax.vidi", "DEV.ILGAX.VIDI", "com.vidi.native"} {
		_, _, err := validateAppBlockRuleRequest(appBlockRuleRequest{
			Platform:    appBlockIOS,
			PackageName: protected,
			RuleType:    appBlockAlways,
			Mode:        appBlockConfigured,
		}, now)
		assert.Error(t, err, "protected iOS bundle %q must be rejected", protected)
	}
}

func TestResolveAppBlockPolicyForPlatformFiltersProtectedIOSBundleIDs(t *testing.T) {
	t.Setenv("IOS_NATIVE_APP_BUNDLE_ID", "com.vidi.native")
	policy := resolveAppBlockPolicyForPlatform(7, appBlockIOS, "UTC", []appBlockRuleRecord{
		{PackageName: "dev.ilgax.vidi", RuleType: appBlockAlways, Mode: appBlockConfigured, Level: 1},
		{PackageName: "com.vidi.native", RuleType: appBlockAlways, Mode: appBlockConfigured, Level: 1},
		{PackageName: "com.example.student", RuleType: appBlockAlways, Mode: appBlockConfigured, Level: 1},
	})
	require.Len(t, policy.Apps, 1)
	assert.Equal(t, "com.example.student", policy.Apps[0].PackageName)
}

func TestV267_IOSRejectsUnsupportedRuleTypesForEveryMode(t *testing.T) {
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	for _, mode := range []string{appBlockConfigured, appBlockDisabled, appBlockInherited} {
		_, _, err := validateAppBlockRuleRequest(appBlockRuleRequest{
			Platform:    appBlockIOS,
			PackageName: "com.example.iosapp",
			RuleType:    appBlockDaily,
			Mode:        mode,
			Config:      json.RawMessage(`{"limit_minutes":30}`),
		}, now)
		assert.Error(t, err, "mode=%s", mode)
	}
}

func TestResolveAppBlockPolicy_DefaultAndroidWireContractIsPreserved(t *testing.T) {
	policy := resolveAppBlockPolicy(4, "UTC", []appBlockRuleRecord{{
		PackageName: "com.example.android",
		RuleType:    appBlockAlways,
		Mode:        appBlockConfigured,
		Level:       1,
	}})
	assert.Equal(t, appBlockAndroid, policy.Platform)
	require.Len(t, policy.Apps, 1)
	assert.Equal(t, "com.example.android", policy.Apps[0].PackageName)
}
