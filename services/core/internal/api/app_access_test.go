package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAppAccessValidationAndEndOfDay(t *testing.T) {
	now := time.Date(2026, 9, 10, 20, 30, 0, 0, time.UTC)
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Istanbul")
	end, err := accessExpiry("day", now)
	require.NoError(t, err)
	require.Equal(t, now.Add(30*time.Minute), end)
	for duration, minutes := range map[string]int{"10m": 10, "30m": 30, "1h": 60} {
		end, err = accessExpiry(duration, now)
		require.NoError(t, err)
		require.Equal(t, now.Add(time.Duration(minutes)*time.Minute), end)
	}
	_, err = accessExpiry("forever", now)
	require.Error(t, err)
	b := appAccessInput{PackageName: "com.video.app", Reason: "schoolwork", Message: "tutorial", Duration: "30m"}
	require.NoError(t, validateAccessInput(b))
	b.PackageName = "com.bad/package"
	require.Error(t, validateAccessInput(b))
	b.PackageName = "com.video.app"
	b.Reason = "unbounded"
	require.Error(t, validateAccessInput(b))
	b.Reason = "other"
	b.Message = string(make([]rune, 281))
	require.Error(t, validateAccessInput(b))
	// DST days use calendar midnight, not a 24-hour addition.
	t.Setenv("SCHOOL_TIMEZONE", "America/New_York")
	start := time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC)
	end, err = accessExpiry("day", start)
	require.NoError(t, err)
	require.Equal(t, 23*time.Hour, end.Sub(start))
}

func TestAppAccessPolicyVetoPreservesRules(t *testing.T) {
	records := []appBlockRuleRecord{{PackageName: "com.video.app", RuleType: appBlockAlways, Mode: appBlockConfigured, Level: 1}}
	p := resolveAppBlockPolicy(1, "UTC", records)
	require.True(t, p.Apps[0].AlwaysBlock)
	require.True(t, p.Apps[0].AllowAccessRequests)
	records[0].Config = map[string]any{"allow_access_requests": false}
	records = append(records, appBlockRuleRecord{PackageName: "com.video.app", RuleType: appBlockAlways, Mode: appBlockConfigured, Level: 3, Config: map[string]any{"allow_access_requests": true}})
	p = resolveAppBlockPolicy(2, "UTC", records)
	require.True(t, p.Apps[0].AlwaysBlock)
	require.False(t, p.Apps[0].AllowAccessRequests)
	records[1].Mode = appBlockDisabled
	p = resolveAppBlockPolicy(3, "UTC", records)
	require.Empty(t, p.Apps) // existing scope precedence is unchanged
}

func TestAppAccessStudentProjectionAndAttention(t *testing.T) {
	raw := json.RawMessage(`{"id":"r","status":"approved","resolved_by":"teacher","responsible_teacher_id":"teacher","incident_id":"incident","student_message":"private","grant":{"id":"grant","approved_by":"teacher","granted_by":"Name","status":"active"}}`)
	safe := studentAccessJSON(raw)
	require.NotContains(t, safe, "resolved_by")
	require.NotContains(t, safe, "incident_id")
	require.NotContains(t, safe, "responsible_teacher_id")
	require.NotContains(t, safe["grant"], "approved_by")
	require.NotContains(t, safe["grant"], "granted_by")
	c := incidentCatalog["app_access_request"]
	severity, attention := incidentDecision(c, 0, true, true, 1)
	require.Equal(t, "warning", severity)
	require.True(t, attention)
	require.True(t, c.Push)
	require.Equal(t, "teacher", c.Audience)
	require.False(t, c.Configurable)
}
