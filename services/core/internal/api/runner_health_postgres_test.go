//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestIncidentsPostgresRunnerHealth(t *testing.T) {
	f := newIncidentFixture(t)
	t.Setenv("RUNNER_HEALTH_AUTH_KEY", runnerHealthTestKey)
	now := time.Now().UTC().Add(-20 * time.Minute)
	report := func(name string, percent int, at time.Time) {
		t.Helper()
		h := testRunnerHealth(percent, at)
		h.RunnerName = name
		body, err := json.Marshal(h)
		require.NoError(t, err)
		r := httptest.NewRequest("POST", "/api/internal/runner-health", strings.NewReader(string(body))).WithContext(f.ctx)
		r.Header.Set("Authorization", "Bearer "+runnerHealthTestKey)
		w := httptest.NewRecorder()
		HandleRunnerHealth(w, r)
		require.Equal(t, 200, w.Code, w.Body.String())
	}
	for n, percent := range []int{74, 75, 79} {
		report("Runner A", percent, now.Add(time.Duration(n)*time.Minute))
	}
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_observation_receipts"))
	report("Runner A", 80, now.Add(3*time.Minute))
	var id uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT id FROM incidents").Scan(&id))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE audience='dev' AND component='system' AND dev_severity='warning' AND requires_attention AND NOT impacted AND teacher_severity IS NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='dev' AND user_id=$1", f.dev))
	for n := 0; n < 5; n++ {
		report("Runner A", 80, now.Add(3*time.Minute))
	}
	require.Equal(t, 1, f.count(t, "SELECT version FROM incidents WHERE id=$1", id))
	report("Runner A", 89, now.Add(4*time.Minute))
	report("Runner A", 90, now.Add(5*time.Minute))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND dev_severity='critical' AND impacted AND requires_attention", id))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='dev'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE reason='impact_escalation'"))
	for n, percent := range []int{79, 75} {
		report("Runner A", percent, now.Add(time.Duration(6+n)*time.Minute))
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NULL AND requires_attention AND occurrence_count=1", id))
	report("Runner B", 92, now.Add(8*time.Minute))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents"))
	// DEV detail/list and push isolation use the real existing API/policy path.
	teacher := f.request("GET", "/api/teacher/incidents", "", "teacher", f.teacher)
	require.Equal(t, 200, teacher.Code)
	require.NotContains(t, teacher.Body.String(), runnerDiskPressure)
	require.Equal(t, 403, f.request("GET", "/api/teacher/system-incidents", "", "teacher", f.teacher).Code)
	require.Equal(t, 404, f.request("GET", "/api/teacher/incidents/"+id.String(), "", "teacher", f.teacher).Code)
	dev := f.request("GET", "/api/teacher/system-incidents", "", "dev", f.dev)
	require.Equal(t, 200, dev.Code)
	require.Contains(t, dev.Body.String(), runnerDiskPressure)
	require.Contains(t, f.request("GET", "/api/teacher/system-incidents/"+id.String(), "", "dev", f.dev).Body.String(), "runner_work_bytes")
	require.Zero(t, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='teacher'"))
	_, err := f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens(user_id,token) VALUES($1,'runner-dev-token'),($2,'runner-teacher-token')`, f.dev, f.teacher)
	require.NoError(t, err)
	sent := 0
	require.NoError(t, dispatchIncidentPushes(f.ctx, func(_ context.Context, token, _, _ string, _ map[string]string, _ string) error {
		require.Equal(t, "runner-dev-token", token)
		sent++
		return nil
	}))
	require.Equal(t, 3, sent) // A warning + escalation; a separate critical runner.
	require.Equal(t, 3, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE outcome='delivered'"))
	report("Runner A", 74, now.Add(9*time.Minute))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NOT NULL", id))
	// Delayed and duplicate observations cannot resurrect pressure after recovery.
	report("Runner A", 95, now.Add(8*time.Minute))
	report("Runner A", 95, now.Add(9*time.Minute))
	report("Runner A", 79, now.Add(10*time.Minute))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_observation_receipts"))
	// A critical episode also resolves immediately on the first healthy reading.
	report("Runner B", 70, now.Add(11*time.Minute))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
}

func TestIncidentsPostgresRunnerHealthConcurrent(t *testing.T) {
	f := newIncidentFixture(t)
	h := testRunnerHealth(85, time.Now().UTC())
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() { defer wg.Done(); errors <- observeRunnerHealth(f.ctx, h) }()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT version FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_observation_receipts"))
}

func TestRunnerMaintenanceMissingPersistenceAndRecovery(t *testing.T) {
	f := newIncidentFixture(t)
	hosts := []string{"cynicalvm", "nexum"}
	now := time.Now().UTC()
	require.NoError(t, reconcileRunnerMaintenanceMissing(f.ctx, hosts, now.Add(-46*time.Minute)))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM runner_health_expectations WHERE expected"))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_maintenance_missing'"))
	require.NoError(t, reconcileRunnerMaintenanceMissing(f.ctx, hosts, now))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_maintenance_missing' AND audience='dev' AND component='system' AND dev_severity='warning' AND requires_attention AND resolved_at IS NULL"))
	require.NoError(t, reconcileRunnerMaintenanceMissing(f.ctx, hosts, now.Add(time.Minute)))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_maintenance_missing'"))
	var concurrent sync.WaitGroup
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		concurrent.Add(1)
		go func() {
			defer concurrent.Done()
			failures <- reconcileRunnerMaintenanceMissing(f.ctx, hosts, now.Add(time.Minute))
		}()
	}
	concurrent.Wait()
	close(failures)
	for failure := range failures {
		require.NoError(t, failure)
	}
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_maintenance_missing'"))
	h := testRunnerHealth(74, time.Now().UTC())
	h.RunnerName = "cynicalvm"
	require.NoError(t, observeRunnerHealth(f.ctx, h))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_maintenance_missing' AND resolved_at IS NULL"))
	require.NoError(t, reconcileRunnerMaintenanceMissing(f.ctx, []string{"cynicalvm"}, now.Add(2*time.Minute)))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_maintenance_missing' AND resolved_at IS NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM runner_health_expectations WHERE expected"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM runner_health_expectations WHERE host_name='nexum' AND NOT expected"))
}

func TestRunnerHealthV2PayloadPostgres(t *testing.T) {
	f := newIncidentFixture(t)
	t.Setenv("RUNNER_HEALTH_AUTH_KEY", runnerHealthTestKey)
	h := testRunnerHealthV2("shared", 6)
	h.ObservedAt = time.Now().UTC().Add(-3 * time.Minute)
	raw, err := json.Marshal(h)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	for _, name := range []string{"runner_toolcache_bytes", "runner_update_bytes", "runner_diag_bytes", "docker_total_bytes", "docker_reclaimable_bytes", "journal_bytes"} {
		payload[name] = nil
	}
	payload["cleanup_reclaimed_bytes"] = 0
	raw, err = json.Marshal(payload)
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "/api/internal/runner-health", strings.NewReader(string(raw))).WithContext(f.ctx)
	r.Header.Set("Authorization", "Bearer "+runnerHealthTestKey)
	w := httptest.NewRecorder()
	HandleRunnerHealth(w, r)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_disk_pressure' AND audience='dev' AND component='system' AND dev_severity='critical'"))
	payload["unknown"] = true
	raw, err = json.Marshal(payload)
	require.NoError(t, err)
	r = httptest.NewRequest("POST", "/api/internal/runner-health", strings.NewReader(string(raw))).WithContext(f.ctx)
	r.Header.Set("Authorization", "Bearer "+runnerHealthTestKey)
	w = httptest.NewRecorder()
	HandleRunnerHealth(w, r)
	require.Equal(t, 400, w.Code)
	h.FreeBytes = 14 << 30 // Watch does not resolve an active critical incident.
	h.FreeBytesAfterCleanup = h.FreeBytes
	h.ObservedAt = h.ObservedAt.Add(time.Minute)
	require.NoError(t, observeRunnerHealth(f.ctx, h))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_disk_pressure' AND resolved_at IS NULL"))
	h.FreeBytes = 16 << 30
	h.FreeBytesAfterCleanup = h.FreeBytes
	h.ObservedAt = h.ObservedAt.Add(time.Minute)
	require.NoError(t, observeRunnerHealth(f.ctx, h))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE type='runner_disk_pressure' AND resolved_at IS NULL"))
}
