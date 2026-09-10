package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIncidentEvidenceThresholds(t *testing.T) {
	for kind, want := range map[string][3]int{
		"device_offline": {21600, 64800, 0}, "dns_missing": {21600, 64800, 0},
		"mdm_unavailable": {21600, 64800, 0}, "connectivity_unstable": {21600, 64800, 0},
		"vpn_offline": {300, 900, 1800}, "dns_degraded": {900, 3600, 10800},
		"private_dns_interference": {900, 3600, 10800}, "notification_access_revoked": {300, 900, 3600},
		"overlay_permission_revoked": {300, 900, 3600}, "background_blocked": {900, 3600, 10800},
		"app_blocking_unavailable": {300, 900, 3600}, "notification_blocking_unavailable": {300, 900, 3600},
		"companion_missing": {3600, 21600, 0}, "required_update": {0, 86400, 259200},
		"companion_outdated": {0, 86400, 259200},
	} {
		t.Run(kind, func(t *testing.T) {
			c := incidentCatalog[kind]
			require.Equal(t, want, [3]int{c.WarningAfter, c.AttentionAfter, c.CriticalAfter})
			if want[0] > 0 {
				severity, attention := incidentDecision(c, time.Duration(want[0])*time.Second-time.Nanosecond, true, false, 1)
				require.Equal(t, "info", severity)
				require.False(t, attention)
			}
			severity, attention := incidentDecision(c, time.Duration(want[0])*time.Second, true, false, 1)
			require.Equal(t, "warning", severity)
			require.False(t, attention)
			_, attention = incidentDecision(c, time.Duration(want[1])*time.Second-time.Nanosecond, true, false, 1)
			require.False(t, attention)
			severity, attention = incidentDecision(c, time.Duration(want[1])*time.Second, true, false, 1)
			require.Equal(t, "warning", severity)
			require.True(t, attention)
			if want[2] > 0 {
				severity, _ = incidentDecision(c, time.Duration(want[2])*time.Second-time.Nanosecond, true, false, 1)
				require.Equal(t, "warning", severity)
				severity, attention = incidentDecision(c, time.Duration(want[2])*time.Second, true, false, 1)
				require.Equal(t, "critical", severity)
				require.True(t, attention)
			} else {
				severity, _ = incidentDecision(c, 365*24*time.Hour, true, false, 100)
				require.Equal(t, "warning", severity)
			}
		})
	}
}

func TestIncidentAbsenceSafetyAndConfirmedEvidence(t *testing.T) {
	for _, kind := range []string{"device_offline", "dns_missing", "mdm_unavailable", "connectivity_unstable"} {
		c := incidentCatalog[kind]
		require.Equal(t, EvidenceAbsence, c.EvidenceClass)
		require.True(t, c.ScheduleAware)
		c.CriticalAfter, c.WarningAfter, c.AttentionAfter, c.RepeatThreshold = 1, 0, 0, 2
		severity, _ := incidentDecision(c, 1000*time.Hour, true, true, 100)
		require.Equal(t, "warning", severity)
	}
	for _, kind := range []string{"device_admin_revoked", "usage_access_revoked", "vpn_permission_revoked", "mdm_removed", "vidi_disabled", "vidi_uninstalled"} {
		c := incidentCatalog[kind]
		require.Equal(t, EvidenceConfirmed, c.EvidenceClass)
		severity, attention := incidentDecision(c, 0, true, true, 1)
		require.Equal(t, "critical", severity)
		require.True(t, attention)
		severity, attention = incidentDecision(c, 0, true, false, 1)
		require.Equal(t, "info", severity)
		require.False(t, attention)
	}
}

func TestIncidentMonitoredDuration(t *testing.T) {
	parse := func(s string) time.Time { v, err := time.Parse(time.RFC3339, s); require.NoError(t, err); return v }
	clock := func(s string) time.Time { v, err := time.Parse("15:04", s); require.NoError(t, err); return v }
	s := incidentSchedule{[]int32{1, 2, 3, 4, 5}, clock("09:00"), clock("17:00"), time.UTC}
	from, to := parse("2026-09-07T09:00:00Z"), parse("2026-09-09T11:00:00Z")
	require.Equal(t, 18*time.Hour, monitoredIncidentDuration([]incidentSchedule{s, s}, from, to))
	require.Equal(t, 0*time.Hour, monitoredIncidentDuration([]incidentSchedule{s}, parse("2026-09-07T18:00:00Z"), parse("2026-09-08T08:00:00Z")))
	require.Equal(t, to.Sub(from), monitoredIncidentDuration(nil, from, to))
	night := incidentSchedule{[]int32{1}, clock("22:00"), clock("02:00"), time.UTC}
	require.Equal(t, 4*time.Hour, monitoredIncidentDuration([]incidentSchedule{night}, from, to))
	zone, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	dst := incidentSchedule{[]int32{0}, clock("00:00"), clock("04:00"), zone}
	require.Equal(t, 3*time.Hour, monitoredIncidentDuration([]incidentSchedule{dst}, parse("2026-03-08T05:00:00Z"), parse("2026-03-08T08:00:00Z")))
}

func TestIncidentEvidenceFreshnessBoundary(t *testing.T) {
	now := time.Now()
	require.True(t, incidentEvidenceFresh(now, now.Add(-incidentEvidenceTTL+time.Nanosecond)))
	require.False(t, incidentEvidenceFresh(now, now.Add(-incidentEvidenceTTL)))
	require.False(t, incidentEvidenceFresh(now, now.Add(time.Second)))
}
