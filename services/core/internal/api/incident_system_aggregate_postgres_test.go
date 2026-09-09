//go:build integration

package api

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func manualComplianceSystemResult(t *testing.T, f incidentFixture, device uuid.UUID, purpose, state string) {
	t.Helper()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO mdm_commands(id,device_id,purpose,request_type,state,command_uuid,created_at) VALUES($1,$2,$3,'InstalledApplicationList',$4,$5,clock_timestamp())`, uuid.New(), device, purpose, state, uuid.New())
	require.NoError(t, err)
}

func TestIncidentsPostgresMDMSystemAggregateStableDelivery(t *testing.T) {
	f, _ := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.one.app", "One")
	cmd := f.prepareCompliance(t, f.device)
	require.NoError(t, acceptTestComplianceReport(f.ctx, cmd, commandReport{CommandUUID: cmd.CommandUUID.String(), Status: "Error"}))
	require.NoError(t, projectComplianceResults(f.ctx))
	_, err := f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET due_since=now()-interval '20 minutes' WHERE device_id=$1", f.device)
	require.NoError(t, err)
	manualComplianceSystemResult(t, f, f.device, "ios:InstalledAppList", CommandStateFailed)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='mdm_pipeline_failure' AND dev_severity='critical'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_affected WHERE recovered_at IS NULL"))
	require.Equal(t, 1, f.count(t, "SELECT (details->>'failed_devices')::int FROM incidents WHERE type='mdm_pipeline_failure'"))
	deliveries := f.count(t, "SELECT count(*) FROM incident_deliveries")
	require.Equal(t, 1, deliveries)
	events := f.count(t, "SELECT count(*) FROM incident_events")
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- ReconcileSystemIncidents(f.ctx) }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	// Reverse the same complete evidence before applying it through the real
	// production membership/lifecycle/delivery path. Input order is irrelevant.
	all := []mdmIncidentEvidence{{device: f.device, student: f.student, request: "InstalledApplicationList", state: CommandStateFailed, impacted: true}, {device: f.device, student: f.student, request: "InstalledApplicationList", state: CommandStateFailed}}
	require.NoError(t, incidentTransaction(f.ctx, func(ctx context.Context, _ sqlExecutor) error { return applySystemMDMFailures(ctx, all) }))
	require.Equal(t, events, f.count(t, "SELECT count(*) FROM incident_events"))
	require.Equal(t, deliveries, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	manualComplianceSystemResult(t, f, f.device, "ios:InstalledAppList", CommandStateAcked)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE dev_severity='critical' AND healthy_since IS NULL"))
	manualComplianceSystemResult(t, f, f.device, "ios:InstalledAppList", CommandStateFailed)
	// A queued manual retry and a successful compliance check leave the manual
	// purpose failed: the root downgrades to Warning, without resolving.
	manualComplianceSystemResult(t, f, f.device, "ios:InstalledAppList", CommandStateQueued)
	success := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, success)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='mdm_pipeline_failure' AND dev_severity='warning' AND resolved_at IS NULL AND healthy_since IS NULL"))
	require.Equal(t, deliveries, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	manualComplianceSystemResult(t, f, f.device, "ios:InstalledAppList", CommandStateAcked)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE healthy_since IS NOT NULL AND resolved_at IS NULL"))
	_, err = f.pool.Exec(f.ctx, "UPDATE incidents SET healthy_since=now()-interval '6 minutes'")
	require.NoError(t, err)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
}

func TestIncidentsPostgresMDMSystemAggregateApplicability(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprintf("ended_%t", ended), func(t *testing.T) {
			f, _ := newComplianceFixture(t)
			f.complianceRule(t, f.device, "com.one.app", "One")
			cmd := f.prepareCompliance(t, f.device)
			require.NoError(t, acceptTestComplianceReport(f.ctx, cmd, commandReport{CommandUUID: cmd.CommandUUID.String(), Status: "Error"}))
			_, err := f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET due_since=now()-interval '20 minutes' WHERE device_id=$1", f.device)
			require.NoError(t, err)
			manualComplianceSystemResult(t, f, f.device, "ios:InstalledAppList", CommandStateFailed)
			require.NoError(t, ReconcileSystemIncidents(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE dev_severity='critical'"))
			if ended {
				_, err = f.pool.Exec(f.ctx, "UPDATE devices SET removed_at=now() WHERE id=$1", f.device)
			} else {
				_, err = f.pool.Exec(f.ctx, "DELETE FROM app_block_rules WHERE device_id=$1", f.device)
			}
			require.NoError(t, err)
			require.NoError(t, ReconcileSystemIncidents(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE dev_severity='warning'"))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_affected WHERE impacted AND recovered_at IS NULL"))
			if ended {
				require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE healthy_since IS NOT NULL"))
			} else {
				require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE healthy_since IS NULL AND (details->>'failed_devices')::int=1"))
			}
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
		})
	}
}

func TestIncidentsPostgresMDMSystemAggregateImpactTransfer(t *testing.T) {
	f, _ := newComplianceFixture(t)
	all := []mdmIncidentEvidence{
		{device: f.device, student: f.student, request: "InstalledApplicationList", state: CommandStateFailed},
		{device: f.device, student: f.student, request: "InstalledApplicationList", state: CommandStateFailed, impacted: true},
		{device: f.otherDevice, student: f.otherStudent, request: "InstalledApplicationList", state: CommandStateFailed},
	}
	apply := func() {
		require.NoError(t, incidentTransaction(f.ctx, func(ctx context.Context, _ sqlExecutor) error { return applySystemMDMFailures(ctx, all) }))
	}
	// A failed commit path must publish neither memberships nor push deliveries.
	require.Error(t, incidentTransaction(f.ctx, func(ctx context.Context, _ sqlExecutor) error {
		if err := applySystemMDMFailures(ctx, all); err != nil {
			return err
		}
		require.Len(t, ctx.Value(incidentNotificationsKey{}).(map[uuid.UUID]bool), 1)
		return errors.New("injected rollback")
	}))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	apply()
	require.Equal(t, 2, f.count(t, "SELECT (details->>'failed_devices')::int FROM incidents"))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_affected WHERE recovered_at IS NULL"))
	deliveries := f.count(t, "SELECT count(*) FROM incident_deliveries")
	events := f.count(t, "SELECT count(*) FROM incident_events WHERE kind='severity_changed' ")
	// Impact moves in a single snapshot, with no transient Warning state.
	all[1].impacted = false
	all[2].impacted = true
	apply()
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE dev_severity='critical'"))
	require.Equal(t, events, f.count(t, "SELECT count(*) FROM incident_events WHERE kind='severity_changed'"))
	require.Equal(t, deliveries, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_affected WHERE device_id=$1 AND impacted", f.otherDevice))
	all[2].impacted = false
	apply()
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE dev_severity='warning' AND resolved_at IS NULL"))
	all[1].impacted = true
	apply()
	apply()
	require.Equal(t, deliveries+1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	// Distinct device count must update even within the normal detail throttle.
	all = all[:2]
	apply()
	require.Equal(t, 1, f.count(t, "SELECT (details->>'failed_devices')::int FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_affected WHERE recovered_at IS NULL"))
	all = nil
	apply()
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL AND healthy_since IS NOT NULL"))
	_, err := f.pool.Exec(f.ctx, "UPDATE incidents SET healthy_since=$1", time.Now().Add(-6*time.Minute))
	require.NoError(t, err)
	apply()
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
}
