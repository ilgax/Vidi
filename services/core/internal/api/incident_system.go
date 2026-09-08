package api

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type mdmIncidentEvidence struct {
	device, student uuid.UUID
	request, state  string
	command         uuid.UUID
	impacted        bool
}

// ReconcileSystemIncidents uses durable command results, not failed pings.
// Only the latest command per purpose/device describes the current condition.
// Raw plists, credentials, certificate bodies and arbitrary error strings never
// enter incident diagnostics.
func ReconcileSystemIncidents(ctx context.Context) error {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT c.device_id,d.student_id,c.request_type,c.state,c.command_uuid FROM (
 SELECT DISTINCT ON(device_id,purpose) device_id,purpose,request_type,state,command_uuid
 FROM mdm_commands WHERE state IN ('failed','acknowledged') AND purpose<>'ios:AppCompliance' ORDER BY device_id,purpose,created_at DESC,id DESC
 ) c JOIN devices d ON d.id=c.device_id WHERE d.removed_at IS NULL`)
	if err != nil {
		return err
	}
	type evidence = mdmIncidentEvidence
	all := []evidence{}
	for rows.Next() {
		var e evidence
		if err = rows.Scan(&e.device, &e.student, &e.request, &e.state, &e.command); err != nil {
			rows.Close()
			return err
		}
		all = append(all, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	compliance, err := complianceSystemEvidence(ctx)
	if err != nil {
		return err
	}
	all = append(all, compliance...)
	groups := map[string][]evidence{}
	for _, e := range all {
		if e.state == CommandStateFailed && !IsDevMode(e.device) {
			e.impacted = e.impacted || e.request == "InstallProfile" || e.request == "DeviceLock" || e.request == "Settings"
			groups[e.request] = append(groups[e.request], e)
		}
	}
	// Include open roots with no current failures so recovery is observed.
	roots, err := dbForContext(ctx).Query(ctx, `SELECT details->>'request_type' FROM incidents WHERE type='mdm_pipeline_failure' AND resolved_at IS NULL`)
	if err != nil {
		return err
	}
	for roots.Next() {
		var component string
		if err = roots.Scan(&component); err != nil {
			roots.Close()
			return err
		}
		if _, ok := groups[component]; !ok {
			groups[component] = nil
		}
	}
	err = roots.Err()
	roots.Close()
	if err != nil {
		return err
	}
	for request, failures := range groups {
		impacted := false
		for _, e := range failures {
			impacted = impacted || e.impacted
		}
		id, err := ObserveIncident(ctx, IncidentObservation{Type: "mdm_pipeline_failure", Component: "mdm", Key: request, Healthy: len(failures) == 0, Impacted: impacted, Details: map[string]any{"error_code": "command_failed", "request_type": request, "failed_devices": len(failures)}})
		if err != nil {
			return err
		}
		if id == uuid.Nil {
			continue
		}
		// Update existing membership before adding current failures, so individual
		// recovery is visible without prematurely resolving the shared root.
		members, err := dbForContext(ctx).Query(ctx, `SELECT device_id,student_id FROM incident_affected WHERE incident_id=$1 AND recovered_at IS NULL`, id)
		if err != nil {
			return err
		}
		old := []evidence{}
		for members.Next() {
			var e evidence
			if err = members.Scan(&e.device, &e.student); err != nil {
				members.Close()
				return err
			}
			old = append(old, e)
		}
		err = members.Err()
		members.Close()
		if err != nil {
			return err
		}
		current := map[uuid.UUID]bool{}
		for _, e := range failures {
			current[e.device] = true
			if err = RecordCorrelatedImpact(ctx, id, e.device, e.student, false, e.impacted); err != nil {
				return err
			}
		}
		for _, e := range old {
			if !current[e.device] {
				if err = RecordCorrelatedImpact(ctx, id, e.device, e.student, true, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func RecordIncidentRepair(ctx context.Context, jobID uuid.UUID, status string) error {
	if !incidentsActive.Load() {
		return nil
	}
	event := "recovery_attempted"
	switch status {
	case RepairStatusRepairing:
		event = "recovery_started"
	case RepairStatusHealthy, RepairStatusRepaired:
		event = "recovery_succeeded"
	case RepairStatusError, RepairStatusManualActionRequired:
		event = "recovery_failed"
	}
	var ids []uuid.UUID
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		// One receipt per durable job state; retries never append the same attempt.
		tag, err := tx.Exec(ctx, `INSERT INTO incident_recovery_receipts(job_id,state) VALUES($1,$2) ON CONFLICT DO NOTHING`, jobID, status)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT i.id FROM incidents i JOIN repair_jobs j ON j.device_id=i.device_id WHERE j.id=$1 AND i.resolved_at IS NULL AND i.type IN ('dns_missing','mdm_unavailable','dns_degraded')`, jobID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err = incidentEvent(ctx, tx, id, time.Now(), event, map[string]any{}, true); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE incidents SET recovery_count=recovery_count+CASE WHEN $2 IN ('recovery_started','recovery_attempted') THEN 1 ELSE 0 END,version=version+1,state=CASE WHEN $2 IN ('recovery_started','recovery_attempted') THEN 'recovering' ELSE 'active' END WHERE id=$1 AND resolved_at IS NULL`, id, event); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		for _, id := range ids {
			broadcastIncident(ctx, id)
		}
	}
	return err
}
