//go:build integration

package api

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestIncidentsPostgresAbsenceRootAndReconnect(t *testing.T) {
	for _, platform := range []string{"android", "ios"} {
		t.Run(platform, func(t *testing.T) {
			f := newIncidentFixture(t)
			_, err := f.pool.Exec(f.ctx, `UPDATE devices SET platform=$2 WHERE id=$1`, f.device, platform)
			require.NoError(t, err)
			now := time.Now().UTC().Truncate(time.Microsecond)
			children := map[string]uuid.UUID{}
			for _, kind := range []string{"dns_missing", "mdm_unavailable", "connectivity_unstable"} {
				children[kind] = f.observe(t, IncidentObservation{Type: kind, DeviceID: &f.device, StudentID: &f.student, At: now.Add(-time.Hour), Impacted: true})
			}
			offline := IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
			root := f.observe(t, offline)
			require.Equal(t, 3, f.count(t, `SELECT count(*) FROM incidents WHERE root_id=$1 AND monitored_since IS NULL AND healthy_since IS NULL AND suppressed AND NOT requires_attention`, root))
			for _, hours := range []int{6, 12, 18, 72} {
				offline.At = now.Add(time.Duration(hours) * time.Hour)
				f.observe(t, offline)
				require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='warning' AND requires_attention=$2`, root, hours >= 18))
				for kind := range children {
					f.observe(t, IncidentObservation{Type: kind, DeviceID: &f.device, StudentID: &f.student, At: offline.At, Impacted: true})
				}
				require.Equal(t, 3, f.count(t, `SELECT count(*) FROM incidents WHERE root_id=$1 AND monitored_since IS NULL AND teacher_severity='info'`, root))
			}
			// A new contact, rather than completion of recovery stability, rearms children.
			reconnected := now.Add(73 * time.Hour)
			offline.At, offline.Healthy = reconnected, true
			f.observe(t, offline)
			for kind, id := range children {
				o := IncidentObservation{Type: kind, DeviceID: &f.device, StudentID: &f.student, At: reconnected, Since: &now, Impacted: true}
				require.Equal(t, id, f.observe(t, o))
				require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND monitored_since=$2 AND root_id IS NULL AND teacher_severity='info' AND NOT suppressed`, id, reconnected))
				for _, hours := range []int{5, 6, 18, 72} {
					o.At = reconnected.Add(time.Duration(hours) * time.Hour)
					f.observe(t, o)
					severity := "warning"
					if hours < 6 {
						severity = "info"
					}
					require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity=$2 AND requires_attention=$3`, id, severity, hours >= 18))
				}
				o.Healthy = true
				o.At = reconnected.Add(73 * time.Hour)
				f.observe(t, o)
				require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NOT NULL`, id))
				o.At = o.At.Add(5 * time.Minute)
				f.observe(t, o)
				require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NOT NULL`, id))
			}
		})
	}
}

func TestIncidentsPostgresTwelveHourOfflineNewDNS(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	o := IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
	f.observe(t, o)
	child := IncidentObservation{Type: "dns_missing", DeviceID: &f.device, StudentID: &f.student, At: now.Add(12 * time.Hour), Since: &now, Impacted: true}
	require.Equal(t, uuid.Nil, f.observe(t, child), "offline silence must not create a child")
	o.At = child.At
	o.Healthy = true
	f.observe(t, o)
	id := f.observe(t, child)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='info' AND monitored_since=$2`, id, child.At))
	child.At = child.At.Add(6 * time.Hour)
	f.observe(t, child)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='warning' AND NOT requires_attention`, id))
}

func TestIncidentsPostgresFreshEvidenceAndRecovery(t *testing.T) {
	for _, kind := range []string{"vpn_offline", "dns_degraded", "private_dns_interference", "notification_access_revoked", "overlay_permission_revoked", "background_blocked", "app_blocking_unavailable", "notification_blocking_unavailable", "companion_missing"} {
		t.Run(kind, func(t *testing.T) {
			f := newIncidentFixture(t)
			now := time.Now().UTC().Truncate(time.Microsecond)
			o := IncidentObservation{Type: kind, DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
			id := f.observe(t, o)
			policy := incidentCatalog[kind]
			end := policy.CriticalAfter
			if end == 0 {
				end = policy.AttentionAfter
			}
			for seconds := 60; seconds <= end; seconds += 60 {
				o.At = now.Add(time.Duration(seconds) * time.Second)
				f.observe(t, o)
			}
			severity := "critical"
			if policy.CriticalAfter == 0 {
				severity = "warning"
			}
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity=$2 AND requires_attention`, id, severity))
			last := o.At
			o.EvidenceAt = &last
			o.At = last.Add(incidentEvidenceTTL)
			f.observe(t, o)
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND suppressed AND monitored_since IS NULL AND healthy_since IS NULL AND resolved_at IS NULL AND NOT requires_attention`, id))
			// Returning failure starts a new grace, not the old incident's age.
			o.EvidenceAt = nil
			o.At = o.At.Add(12 * time.Hour)
			f.observe(t, o)
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='info' AND monitored_since=$2 AND NOT suppressed`, id, o.At))
			o.Healthy = true
			o.At = o.At.Add(time.Minute)
			f.observe(t, o)
			last = o.At
			o.EvidenceAt = &last
			o.At = o.At.Add(5 * time.Minute)
			f.observe(t, o)
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND healthy_since IS NULL AND resolved_at IS NULL`, id), "expired healthy telemetry cannot complete recovery")
			o.EvidenceAt = nil
			for n := 0; n <= 5; n++ {
				o.At = o.At.Add(time.Minute)
				f.observe(t, o)
			}
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NOT NULL`, id))
		})
	}
}

func TestIncidentsPostgresAbsenceScheduleAndPreferences(t *testing.T) {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `INSERT INTO schedules VALUES($1,'{1,2,3,4,5}','09:00','17:00','UTC')`, f.student)
	require.NoError(t, err)
	start := time.Date(2026, 9, 7, 9, 0, 0, 0, time.UTC)
	for _, kind := range []string{"device_offline", "dns_missing", "mdm_unavailable", "connectivity_unstable"} {
		// Use independent devices so the offline root cannot mask this schedule test.
		device := uuid.New()
		_, err = f.pool.Exec(f.ctx, `INSERT INTO devices(id,student_id)VALUES($1,$2)`, device, f.student)
		require.NoError(t, err)
		o := IncidentObservation{Type: kind, DeviceID: &device, StudentID: &f.student, At: start, Impacted: true}
		id := f.observe(t, o)
		for _, tc := range []struct {
			at                    time.Time
			hours                 int
			suppressed, attention bool
		}{
			{start.Add(6 * time.Hour), 6, false, false},
			{start.Add(12 * time.Hour), 8, true, false},
			{start.Add(24 * time.Hour), 8, false, false},
			{start.Add(50 * time.Hour), 18, false, true},
		} {
			o.At = tc.at
			f.observe(t, o)
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='warning' AND suppressed=$2 AND requires_attention=$3`, id, tc.suppressed, tc.attention))
		}
		resp := f.request("PUT", "/api/teacher/incidents/preferences/"+kind, `{"visible":true,"grace_seconds":0,"attention_seconds":0,"repeat_threshold":2}`, "teacher", f.teacher)
		require.Equal(t, 200, resp.Code)
		o.At = start.Add(74 * time.Hour)
		f.observe(t, o)
		require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='critical'`, id))
	}
}

func TestIncidentsPostgresUnknownAndExpiredSignals(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	o := IncidentObservation{Type: "dns_degraded", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
	id := f.observe(t, o)
	observeProtectionIncidentsAt(f.ctx, f.device, f.student, ProtectionHealth{DNSProtection: "unknown"}, now.Add(time.Minute), now.Add(time.Minute))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND monitored_since IS NULL AND healthy_since IS NULL AND resolved_at IS NULL`, id))
	old := now
	o.EvidenceAt = &old
	o.At = now.Add(90 * time.Second)
	f.observe(t, o)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND monitored_since IS NULL AND suppressed`, id), "an old worker snapshot cannot undo a newer unknown report")
	o.EvidenceAt = nil
	o.At = now.Add(2 * time.Minute)
	f.observe(t, o)
	require.NoError(t, expireDeviceIncidentEvidence(f.ctx, f.device, f.student, now.Add(7*time.Minute)))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND suppressed AND monitored_since IS NULL`, id))
}

func TestIncidentsPostgresEvidenceUpgradeAndOlderSnapshot(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	root := f.observe(t, IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true})
	o := IncidentObservation{Type: "dns_degraded", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
	id := f.observe(t, o)
	_, err := f.pool.Exec(f.ctx, `UPDATE incidents SET details='{}',root_id=$2,teacher_severity='critical',monitored_since=$3 WHERE id=$1`, id, root, now.Add(-12*time.Hour))
	require.NoError(t, err)
	o.At = now.Add(time.Minute)
	f.observe(t, o)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND root_id IS NULL AND teacher_severity='info' AND monitored_since=$2`, id, o.At))
	// Cached older reports and a delayed expiry scan cannot overwrite a new report.
	old := now
	o.EvidenceAt = &old
	o.At = now.Add(2 * time.Minute)
	o.Healthy = true
	f.observe(t, o)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND healthy_since IS NULL AND NOT suppressed`, id))
	o.EvidenceAt = nil
	o.Reevaluate = true
	o.Unavailable = true
	f.observe(t, o)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND NOT suppressed`, id))
	// Existing active absence severity is capped even on the first recovery report.
	_, err = f.pool.Exec(f.ctx, `UPDATE incidents SET teacher_severity='critical' WHERE id=$1`, root)
	require.NoError(t, err)
	f.observe(t, IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: now.Add(3 * time.Minute), Healthy: true})
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='critical'`, root))
}

func TestIncidentsPostgresFreshGapWithoutWorker(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	o := IncidentObservation{Type: "vpn_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
	id := f.observe(t, o)
	o.At = now.Add(time.Minute)
	f.observe(t, o)
	o.At = now.Add(12 * time.Hour)
	f.observe(t, o)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND teacher_severity='info' AND monitored_since=$2 AND NOT requires_attention`, id, o.At))
}
