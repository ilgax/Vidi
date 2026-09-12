//go:build integration

package api

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestIncidentsPostgresBackgroundWorkDeadlinesAndIsolation(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	job := uuid.New()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO repair_jobs(id,device_id,status,updated_at) VALUES($1,$2,'repairing',$3)`, job, f.device, now.Add(-4*time.Minute))
	require.NoError(t, err)
	// Device response waits beyond 90 seconds are handled by the ordinary expiry
	// worker. Only a missed server cleanup deadline opens this developer warning.
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents"))
	_, err = f.pool.Exec(f.ctx, `UPDATE repair_jobs SET updated_at=$1 WHERE id=$2`, now.Add(-backgroundWorkGrace), job)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now))
	var id uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT id FROM incidents WHERE type='recovery_worker_failure'").Scan(&id))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE audience='dev' AND dev_severity='warning' AND teacher_severity IS NULL AND NOT impacted AND requires_attention"))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='teacher'"))
	require.Equal(t, 404, f.request("GET", "/api/teacher/incidents/"+id.String(), "", "teacher", f.teacher).Code)
	response := f.request("GET", "/api/teacher/system-incidents/"+id.String(), "", "dev", f.dev)
	require.Equal(t, 200, response.Code)
	require.Contains(t, response.Body.String(), `"overdue_count":1`)
	require.NotContains(t, response.Body.String(), job.String())
	require.NotContains(t, response.Body.String(), f.device.String())
	for n := 0; n < 5; n++ {
		require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now))
	}
	require.Equal(t, 1, f.count(t, "SELECT version FROM incidents WHERE id=$1", id))
	// Returning to a terminal device-unreachable state is a positive observation
	// that the expiry worker did its work, not proof that the device recovered.
	_, err = f.pool.Exec(f.ctx, `UPDATE repair_jobs SET status='device_unreachable',updated_at=$1 WHERE id=$2`, now, job)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(time.Minute)))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(6*time.Minute)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
	// The warning's own unsent notification cannot create a new backlog warning.
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
}

func TestIncidentsPostgresBackgroundPushRetriesAndClockEvidence(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	root := f.observe(t, IncidentObservation{Type: "database_degraded", Key: "test", At: now})
	_, err := f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET created_at=$1,next_attempt_at=$2 WHERE incident_id=$3`, now.Add(-time.Hour), now.Add(time.Minute), root)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE type='job_backlog'"))
	_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET next_attempt_at=$1 WHERE incident_id=$2`, now.Add(-5*time.Minute), root)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='job_backlog' AND dev_severity='warning' AND NOT impacted"))
	_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET next_attempt_at=$1 WHERE incident_id=$2`, now.Add(time.Hour), root)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(time.Minute)))
	// A future creation timestamp cannot turn an active warning into recovery.
	_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET created_at=$1 WHERE incident_id=$2`, now.Add(time.Hour), root)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(6*time.Minute)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='job_backlog' AND resolved_at IS NULL AND suppressed AND suppression_reason='evidence_unavailable'"))
	_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET completed_at=$1,outcome='no_recipient' WHERE incident_id=$2`, now, root)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(7*time.Minute)))
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(12*time.Minute)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='job_backlog' AND resolved_at IS NOT NULL"))
}

func TestIncidentsPostgresBackgroundWorkConcurrentAndQueryFailure(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO repair_jobs(id,device_id,status,updated_at) VALUES($1,$2,'repairing',$3)`, uuid.New(), f.device, now.Add(-10*time.Minute))
	require.NoError(t, err)
	var workers sync.WaitGroup
	errors := make(chan error, 8)
	for n := 0; n < 8; n++ {
		workers.Add(1)
		go func() { defer workers.Done(); errors <- reconcileBackgroundWorkIncidents(f.ctx, now) }()
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT version FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	_, err = f.pool.Exec(f.ctx, `INSERT INTO repair_jobs(id,device_id,status,updated_at) VALUES($1,$2,'repairing',$3)`, uuid.New(), f.otherDevice, now.Add(-10*time.Minute))
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(time.Minute)))
	require.Equal(t, 2, f.count(t, "SELECT (details->>'overdue_count')::int FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT occurrence_count FROM incidents"))
	_, err = f.pool.Exec(f.ctx, `UPDATE repair_jobs SET status='device_unreachable',updated_at=$1`, now.Add(2*time.Minute))
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(2*time.Minute)))
	_, err = f.pool.Exec(f.ctx, `ALTER TABLE repair_jobs RENAME COLUMN updated_at TO broken_fixture_column`)
	require.NoError(t, err)
	require.Error(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(10*time.Minute)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL AND requires_attention"))
	_, err = f.pool.Exec(f.ctx, `ALTER TABLE repair_jobs RENAME COLUMN broken_fixture_column TO updated_at`)
	require.NoError(t, err)
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(11*time.Minute)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
	require.NoError(t, reconcileBackgroundWorkIncidents(f.ctx, now.Add(16*time.Minute)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
}
