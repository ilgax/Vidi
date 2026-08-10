package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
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
