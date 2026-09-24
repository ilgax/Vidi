package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Only corroborated, explicit HTTP 5xx responses establish this shared root.
// Timeouts, DNS silence and offline devices cannot prove a backend outage.
func ReconcileDNSBackendIncidents(ctx context.Context) error {
	type evidence struct {
		device, student         uuid.UUID
		health                  ProtectionHealth
		fresh, monitored, ended bool
	}
	rows, err := dbForContext(ctx).Query(ctx, `SELECT id,student_id,COALESCE(protection_health,'{}'::jsonb),protection_health_reported_at,removed_at IS NOT NULL FROM devices WHERE protection_health IS NOT NULL OR removed_at IS NOT NULL`)
	if err != nil {
		return err
	}
	all := map[uuid.UUID]evidence{}
	now := time.Now()
	for rows.Next() {
		var e evidence
		var raw []byte
		var reported *time.Time
		if err = rows.Scan(&e.device, &e.student, &raw, &reported, &e.ended); err != nil {
			rows.Close()
			return err
		}
		if json.Unmarshal(raw, &e.health) != nil {
			continue
		}
		e.fresh = reported != nil && now.Sub(*reported) < 3*time.Minute
		all[e.device] = e
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var root *uuid.UUID
	if err = dbForContext(ctx).QueryRow(ctx, `SELECT (SELECT id FROM incidents WHERE dedup_key='dns_backend_outage:http_5xx' AND resolved_at IS NULL)`).Scan(&root); err != nil {
		return err
	}
	failed := map[uuid.UUID]evidence{}
	for id, e := range all {
		if !e.ended && e.fresh && !IsDevMode(ctx, id) && e.health.DNSProtection == "degraded" && e.health.DNSProtectionDegradedReason == "http_5xx" && e.health.DNSProtectionDegradedDurationMS != nil && *e.health.DNSProtectionDegradedDurationMS >= 120000 {
			active, err := isStudentInActiveHours(ctx, e.student)
			if err != nil {
				return err
			}
			e.monitored = active
			failed[id] = e
		}
	}
	if root == nil && len(failed) < 2 {
		return nil
	}
	unknown := false
	updates := []correlatedImpact{}
	if root != nil {
		members, err := dbForContext(ctx).Query(ctx, `SELECT device_id,student_id FROM incident_affected WHERE incident_id=$1 AND recovered_at IS NULL`, *root)
		if err != nil {
			return err
		}
		var previous []evidence
		for members.Next() {
			var e evidence
			if err = members.Scan(&e.device, &e.student); err != nil {
				members.Close()
				return err
			}
			previous = append(previous, e)
		}
		err = members.Err()
		members.Close()
		if err != nil {
			return err
		}
		for _, e := range previous {
			if _, stillFailed := failed[e.device]; stillFailed {
				continue
			}
			latest, exists := all[e.device]
			healthy := exists && (latest.ended || (latest.fresh && latest.health.DNSProtection == "monitored"))
			if !healthy {
				unknown = true
			}
			updates = append(updates, correlatedImpact{e.device, e.student, healthy, false})
		}
	}
	impacted := false
	for _, e := range failed {
		impacted = impacted || e.monitored
	}
	id, err := ObserveIncident(ctx, IncidentObservation{Type: "dns_backend_outage", Key: "http_5xx", Component: "dns", Healthy: len(failed) == 0 && !unknown, Impacted: impacted, Details: map[string]any{"error_code": "http_5xx", "corroborating_devices": len(failed), "awaiting_recovery_evidence": unknown}})
	if err != nil || id == uuid.Nil {
		return err
	}
	for _, e := range failed {
		updates = append(updates, correlatedImpact{e.device, e.student, false, e.monitored})
		_, err = dbForContext(ctx).Exec(ctx, `UPDATE incidents SET root_id=$1 WHERE device_id=$2 AND type='dns_degraded' AND resolved_at IS NULL AND root_id IS DISTINCT FROM $1`, id, e.device)
		if err != nil {
			return err
		}
	}
	if err = recordCorrelatedImpacts(ctx, id, updates); err != nil {
		return err
	}
	// Recovered roots no longer mask any remaining independent symptom.
	_, err = dbForContext(ctx).Exec(ctx, `UPDATE incidents c SET root_id=NULL WHERE c.root_id=$1 AND NOT EXISTS(SELECT 1 FROM incident_affected a WHERE a.incident_id=$1 AND a.device_id=c.device_id AND a.recovered_at IS NULL AND a.impacted)`, id)
	return err
}
