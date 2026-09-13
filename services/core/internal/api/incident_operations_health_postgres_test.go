//go:build integration

package api

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func advanceOperationsReport(report *operationsHealthReport, now time.Time) {
	report.Generated = float64(now.Unix())
	for h := range report.Hosts {
		for c := range report.Hosts[h].Checks {
			value := report.Generated
			report.Hosts[h].Checks[c].Observed = &value
		}
	}
}

func TestIncidentsPostgresOperationsProjectionContract(t *testing.T) {
	path := os.Getenv("VIDI_TEST_OPERATIONS_HEALTH_REPORT")
	if path == "" {
		t.Skip("VIDI_TEST_OPERATIONS_HEALTH_REPORT is not set")
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var header struct {
		Generated float64 `json:"generated_at"`
	}
	require.NoError(t, json.Unmarshal(raw, &header))
	// Evaluate the fixture at its source time. Separate file tests enforce actual
	// wall-clock freshness; slow CI compilation must not age out this contract.
	now := operationsTime(header.Generated)
	report, err := readOperationsHealth(path, now)
	require.NoError(t, err)
	f := newIncidentFixture(t)
	require.NoError(t, reconcileOperationsHealth(f.ctx, report, now))
	require.Equal(t, 3, f.count(t, "SELECT count(*) FROM incidents WHERE audience='dev' AND NOT impacted AND dev_severity='warning'"))
	for _, kind := range []string{"host_capacity_pressure", "host_service_failed", "host_timer_failed"} {
		require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='"+kind+"'"))
	}
}

func TestIncidentsPostgresOperationsRecoveryGap(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	report := operationsReportFixture(now, "verifier")
	report.Hosts[0].Checks[0].Status = "failure"
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now))
	report.Hosts[0].Checks[0].Status = "healthy"
	advanceOperationsReport(&report, now.Add(30*time.Second))
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now.Add(30*time.Second)))
	require.NoError(t, reconcileOperationsHealth(f.ctx, nil, now.Add(240*time.Second)))
	for seconds := 270; seconds <= 540; seconds += 30 {
		at := now.Add(time.Duration(seconds) * time.Second)
		advanceOperationsReport(&report, at)
		require.NoError(t, reconcileOperationsHealth(f.ctx, &report, at))
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='host_worker_stale' AND resolved_at IS NULL"))
	advanceOperationsReport(&report, now.Add(570*time.Second))
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now.Add(570*time.Second)))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
}

func TestIncidentsPostgresOperationsHealthLifecycleAndReplay(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	report := operationsReportFixture(now, "production")
	host := report.Hosts[0].ID
	// A healthy source watermark is retained even before any incident exists.
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents"))
	for i := range report.Hosts[0].Checks {
		if report.Hosts[0].Checks[i].Key == "core" {
			report.Hosts[0].Checks[i].Status = "failure"
		}
	}
	report.Generated++
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now.Add(time.Second)))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents"), "same source sample cannot be rewritten as failure")
	advanceOperationsReport(&report, now.Add(30*time.Second))
	var workers sync.WaitGroup
	errors := make(chan error, 8)
	for n := 0; n < 8; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			errors <- reconcileOperationsHealth(f.ctx, &report, now.Add(30*time.Second))
		}()
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='host_service_failed' AND audience='dev' AND dev_severity='warning' AND NOT impacted AND version=1"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	var id string
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT id FROM incidents WHERE type='host_service_failed'").Scan(&id))
	require.Equal(t, 404, f.request("GET", "/api/teacher/incidents/"+id, "", "teacher", f.teacher).Code)
	response := f.request("GET", "/api/teacher/system-incidents/"+id, "", "dev", f.dev)
	require.Equal(t, 200, response.Code)
	require.Contains(t, response.Body.String(), host)
	for i := range report.Hosts[0].Checks {
		report.Hosts[0].Checks[i].Status = "healthy"
	}
	for elapsed := 60; elapsed <= 330; elapsed += 30 {
		advanceOperationsReport(&report, now.Add(time.Duration(elapsed)*time.Second))
		require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now.Add(time.Duration(elapsed)*time.Second)))
	}
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
	advanceOperationsReport(&report, now.Add(360*time.Second))
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now.Add(360*time.Second)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='host_service_failed' AND resolved_at IS NOT NULL"))
	advanceOperationsReport(&report, now.Add(330*time.Second))
	for i := range report.Hosts[0].Checks {
		if report.Hosts[0].Checks[i].Key == "core" {
			report.Hosts[0].Checks[i].Status = "failure"
		}
	}
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now.Add(360*time.Second)))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
}

func TestIncidentsPostgresOperationsMissingReportAndRetirement(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	report := operationsReportFixture(now, "verifier")
	for i := range report.Hosts[0].Checks {
		if report.Hosts[0].Checks[i].Kind == "timer" {
			report.Hosts[0].Checks[i].Status = "failure"
		}
	}
	require.NoError(t, reconcileOperationsHealth(f.ctx, nil, now))
	require.Zero(t, f.count(t, "SELECT count(*) FROM incidents"))
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now))
	require.NoError(t, reconcileOperationsHealth(f.ctx, nil, now.Add(150*time.Second)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='host_timer_failed' AND suppressed AND resolved_at IS NULL AND healthy_since IS NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='operations_health_unavailable' AND NOT impacted"))
	// A complete newer active-host snapshot ends monitoring; it does not claim a healthy timer.
	report.Hosts = []operationsHealthHost{}
	report.Generated = float64(now.Add(180 * time.Second).Unix())
	require.NoError(t, reconcileOperationsHealth(f.ctx, &report, now.Add(180*time.Second)))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='host_timer_failed' AND resolved_at IS NOT NULL AND details->>'monitoring_ended'='true'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_events WHERE kind='monitoring_ended'"))
	// An incomplete/corrupt snapshot must leave existing state and receipt unchanged.
	report = operationsReportFixture(now.Add(181*time.Second), "production")
	report.Hosts[0].Checks = nil
	before := f.count(t, "SELECT sum(version)::int FROM incidents")
	require.Error(t, reconcileOperationsHealth(f.ctx, &report, now.Add(181*time.Second)))
	require.Equal(t, before, f.count(t, "SELECT sum(version)::int FROM incidents"))
	var details json.RawMessage
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT details FROM incidents WHERE type='host_timer_failed'").Scan(&details))
	require.Contains(t, string(details), `"monitoring_ended": true`)
}
