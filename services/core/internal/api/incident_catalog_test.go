package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIncidentTimingAndPushPolicy(t *testing.T) {
	for _, tc := range []struct {
		kind            string
		seconds         int
		impact          bool
		severity        string
		attention, push bool
	}{
		{"vpn_offline", 30, true, "info", false, false}, {"vpn_offline", 300, true, "warning", false, false}, {"vpn_offline", 1800, true, "critical", true, false},
		{"dns_degraded", 119, true, "info", false, false}, {"dns_degraded", 10800, true, "critical", true, false},
		{"device_offline", 21600, true, "warning", false, false}, {"device_offline", 64800, true, "warning", true, false}, {"device_offline", 86400, true, "warning", true, false},
		{"device_admin_revoked", 0, true, "critical", true, true}, {"usage_access_revoked", 0, true, "critical", true, false},
		{"overlay_permission_revoked", 600, false, "warning", false, false}, {"notification_access_revoked", 3600, true, "critical", true, false},
	} {
		t.Run(tc.kind+time.Duration(tc.seconds).String(), func(t *testing.T) {
			c := incidentCatalog[tc.kind]
			severity, attention := incidentDecision(c, time.Duration(tc.seconds)*time.Second, tc.impact, true, 1)
			require.Equal(t, tc.severity, severity)
			require.Equal(t, tc.attention, attention)
			require.Equal(t, tc.push, c.Push)
		})
	}
}
func TestIncidentCatalogAudienceAndSettingsSafety(t *testing.T) {
	for _, c := range incidentCatalog {
		require.Contains(t, []string{"teacher", "dev", "both"}, c.Audience)
		if c.Audience == "dev" {
			for _, impact := range []bool{false, true} {
				severity, _ := incidentDecision(c, 0, impact, false, 1)
				if impact {
					require.Equal(t, "critical", severity)
				} else {
					require.Equal(t, "warning", severity)
				}
			}
		}
		if c.Tamper {
			require.False(t, c.Absence)
			require.False(t, c.Configurable)
			require.Error(t, validateIncidentPreference(c, IncidentPreference{Visible: false}))
		}
	}
	require.False(t, incidentCatalog["vpn_permission_revoked"].Wired)
	require.False(t, incidentCatalog["vidi_uninstalled"].Wired)
	_, attention := incidentDecision(incidentCatalog["vpn_offline"], time.Minute, true, false, 4)
	require.True(t, attention)
}
