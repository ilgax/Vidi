//go:build integration

package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIncidentsPostgresAccessibilityDisabledPushAndRecovery(t *testing.T) {
	fixture := newIncidentFixture(t)
	now := time.Now().UTC()
	_, err := fixture.pool.Exec(fixture.ctx, `INSERT INTO incident_mutes(student_id,user_id,until_at) VALUES($1,$2,now()+interval '1 hour')`, fixture.student, fixture.teacher)
	require.NoError(t, err)
	for _, state := range []string{"", "unknown", "not_setup"} {
		require.Nil(t, accessibilityIncidentObservation(fixture.device, fixture.student, state, now, now))
	}
	require.Equal(t, 0, fixture.count(t, "SELECT count(*) FROM incidents"))
	observation := accessibilityIncidentObservation(fixture.device, fixture.student, "disabled", now, now)
	id := fixture.observe(t, *observation)
	fixture.observe(t, *observation)
	require.Equal(t, 1, fixture.count(t, "SELECT count(*) FROM incidents WHERE teacher_severity='critical' AND requires_attention=true AND resolved_at IS NULL"))
	require.Equal(t, 1, fixture.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='teacher'"))
	response := fixture.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", fixture.teacher)
	require.Equal(t, 200, response.Code)
	require.Contains(t, response.Body.String(), id.String())
	later := now.Add(time.Second)
	fixture.observe(t, *accessibilityIncidentObservation(fixture.device, fixture.student, "enabled", later, later))
	require.Equal(t, 1, fixture.count(t, "SELECT count(*) FROM incidents WHERE state='resolved'"))
}
