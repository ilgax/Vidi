package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

func observeProtectionIncidents(ctx context.Context, device, student uuid.UUID, h ProtectionHealth) {
	now := time.Now().UTC()
	observeProtectionIncidentsAt(ctx, device, student, h, now, now)
}

func observeProtectionIncidentsAt(ctx context.Context, device, student uuid.UUID, h ProtectionHealth, now, observed time.Time) {
	if observation := accessibilityIncidentObservation(device, student, h.Accessibility, now, observed); observation != nil {
		if _, err := ObserveIncident(ctx, *observation); err != nil {
			slog.Error("accessibility incident observation failed", "err", err)
		}
	}
	observe := func(kind string, known, healthy, impact, confirmed bool) {
		_, err := ObserveIncident(ctx, IncidentObservation{Type: kind, DeviceID: &device, StudentID: &student, At: now, EvidenceAt: &observed, Unavailable: !known, Healthy: healthy, Impacted: impact, Confirmed: confirmed, Details: map[string]any{"vpn": h.VPN, "dns_protection": h.DNSProtection, "device_admin": h.DeviceAdmin, "notification_access": h.NotificationAccess, "overlay_permission": h.OverlayPermission, "usage_access": h.UsageAccess}})
		if err != nil {
			slog.Error("incident observation failed", "type", kind, "err", err)
		}
	}
	blockingRequired := false
	if h.NotificationAccess == "denied" || h.OverlayPermission == "denied" {
		if policy, err := appBlockPolicyForDevice(ctx, device); err == nil {
			blockingRequired = incidentBlockingRequired(policy, time.Now())
		} else {
			slog.Warn("incident policy evidence unavailable", "device_id", device, "err", err)
		}
	}
	observe("vpn_offline", h.VPN == "active" || h.VPN == "inactive", h.VPN == "active" || !vpnMonitoringExpected(h), h.VPN == "inactive" && vpnMonitoringExpected(h), false)
	if err := reconcileVPNIncidents(ctx, device, student, h.VPNRecovery, time.Now().UTC()); err != nil {
		slog.Warn("VPN incident reconciliation deferred", "device_id", device, "err", err)
	}
	observeDeviceCondition(ctx, device, student, "device_admin_revoked", h.DeviceAdmin == "active", h.DeviceAdmin == "inactive", h.DeviceAdmin == "inactive")
	if h.UsageAccess != "" && h.UsageAccess != "unknown" {
		observeDeviceCondition(ctx, device, student, "usage_access_revoked", h.UsageAccess == "allowed", h.UsageAccess == "denied", h.UsageAccess == "denied")
	}
	observe("dns_degraded", h.DNSProtection == "monitored" || h.DNSProtection == "degraded", h.DNSProtection == "monitored", h.DNSProtection == "degraded", false)
	// Permission telemetry is reliable; required enforcement impact needs policy
	// evidence. Do not claim blocking is impaired just because access is denied.
	observe("notification_access_revoked", h.NotificationAccess == "allowed" || h.NotificationAccess == "denied", h.NotificationAccess == "allowed", blockingRequired, false)
	observe("overlay_permission_revoked", h.OverlayPermission == "allowed" || h.OverlayPermission == "denied", h.OverlayPermission == "allowed", blockingRequired, false)
}

func accessibilityIncidentObservation(device, student uuid.UUID, state string, now, observed time.Time) *IncidentObservation {
	if !oneOf(state, "enabled", "disabled") || !incidentEvidenceFresh(now, observed) {
		return nil
	}
	return &IncidentObservation{Type: "accessibility_disabled", DeviceID: &device, StudentID: &student,
		At: now, EvidenceAt: &observed, Healthy: state == "enabled", Impacted: state == "disabled",
		Confirmed: state == "disabled", Details: map[string]any{"accessibility": state}}
}

func incidentBlockingRequired(policy *AppBlockPolicy, now time.Time) bool {
	if policy == nil {
		return false
	}
	loc, err := time.LoadLocation(policy.SchoolTimezone)
	if err != nil {
		return false
	}
	for _, app := range policy.Apps {
		if app.AlwaysBlock || (app.TemporaryBlockUntil != nil && now.Before(*app.TemporaryBlockUntil)) {
			return true
		}
		if app.Curfew != nil {
			start, e1 := time.Parse("15:04", app.Curfew.Start)
			end, e2 := time.Parse("15:04", app.Curfew.End)
			days := make([]int32, len(app.Curfew.Days))
			for n, d := range app.Curfew.Days {
				days[n] = int32(d)
			}
			if e1 == nil && e2 == nil && scheduleActiveAt(now.In(loc), days, start, end) {
				return true
			}
		}
	}
	// Quota exhaustion is device-local evidence; merely having an allowance
	// configured does not establish that enforcement is currently required.
	return false
}

func StartIncidentWorker(ctx context.Context) {
	SafeGo(func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		var nextRunnerMaintenanceScan time.Time
		for {
			runCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
			if err := ReconcileStudentTransfers(runCtx); err != nil {
				slog.Error("student transfer reconciliation failed", "err", err)
			}
			if err := ExpireAppAccess(runCtx); err != nil {
				slog.Error("app access expiry failed", "err", err)
			}
			if err := ReconcileBackgroundWorkIncidents(runCtx); err != nil {
				slog.Error("background work incident reconciliation failed", "err", err)
			}
			if !time.Now().Before(nextRunnerMaintenanceScan) {
				if err := ReconcileRunnerMaintenanceMissing(runCtx); err != nil {
					slog.Error("runner maintenance heartbeat reconciliation failed", "err", err)
				}
				nextRunnerMaintenanceScan = time.Now().Add(5 * time.Minute)
			}
			if err := ReconcileOperationsHealthIncidents(runCtx); err != nil {
				slog.Error("operations health incident reconciliation failed", "err", err)
			}
			if err := ReconcileIncidents(runCtx); err != nil {
				slog.Error("incident reconciliation failed", "err", err)
			}
			if err := DispatchIncidentPushes(runCtx); err != nil {
				slog.Error("incident delivery failed", "err", err)
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

// ReconcileIncidents evaluates current telemetry; it never copies semantics from
// legacy alerts. A UUID cursor bounds memory while freeing cursors before writes.
func ReconcileIncidents(ctx context.Context) error {
	if !incidentsActive.Load() {
		return nil
	}
	if on, err := IsMaintenanceMode(ctx); err != nil {
		return err
	} else if on {
		return nil
	}
	muteRows, err := dbForContext(ctx).Query(ctx, `SELECT student_id FROM incident_mutes WHERE until_monitoring AND until_at>now()`)
	if err != nil {
		return err
	}
	var muted []uuid.UUID
	for muteRows.Next() {
		var id uuid.UUID
		if err = muteRows.Scan(&id); err != nil {
			muteRows.Close()
			return err
		}
		muted = append(muted, id)
	}
	err = muteRows.Err()
	muteRows.Close()
	if err != nil {
		return err
	}
	for _, id := range muted {
		active, err := isStudentInActiveHours(ctx, id)
		if err != nil {
			return err
		}
		if active {
			if _, err = dbForContext(ctx).Exec(ctx, `DELETE FROM incident_mutes WHERE student_id=$1 AND until_monitoring`, id); err != nil {
				return err
			}
		}
	}
	cursor := uuid.Nil
	for {
		rows, err := dbForContext(ctx).Query(ctx, `SELECT id,student_id,GREATEST(last_management_checkin,last_dns_at,enrolled_at),COALESCE(last_dns_at,enrolled_at),removed_at,protection_health,protection_health_reported_at,COALESCE(android_user_state,''),COALESCE(incident_removal_source,''),last_management_checkin,last_dns_at,enrolled_at FROM devices WHERE id>$1 ORDER BY id LIMIT 100`, cursor)
		if err != nil {
			return err
		}
		type device struct {
			id, student              uuid.UUID
			contact, dns             time.Time
			removed, reported        *time.Time
			health                   []byte
			lastManagement, lastDNS  *time.Time
			enrolled                 time.Time
			userState, removalSource string
		}
		batch := []device{}
		for rows.Next() {
			var d device
			if err = rows.Scan(&d.id, &d.student, &d.contact, &d.dns, &d.removed, &d.health, &d.reported, &d.userState, &d.removalSource, &d.lastManagement, &d.lastDNS, &d.enrolled); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, d)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		now := time.Now().UTC()
		for _, d := range batch {
			cursor = d.id
			if IsDevMode(d.id) {
				continue
			}
			if d.removed != nil {
				if err := closeRemovedDeviceIncidents(ctx, d.id); err != nil {
					return err
				}
				// A terminal enrollment state is confirmed. Existing pre-cutover removals
				// become quiet activity; only the authenticated CheckOut path asserts MDM
				// tampering and top-tier delivery.
				if d.removalSource == "mdm checkout" {
					observeDeviceCondition(ctx, d.id, d.student, "mdm_removed", false, true, true)
				} else if now.Sub(*d.removed) < 30*24*time.Hour {
					if _, err := ObserveIncident(ctx, IncidentObservation{Type: "device_removed", DeviceID: &d.id, StudentID: &d.student, Since: d.removed, OccurrenceKey: "removal:" + d.id.String() + ":" + d.removed.UTC().Format(time.RFC3339Nano)}); err != nil {
						return err
					}
				}
				continue
			}
			observeDeviceCondition(ctx, d.id, d.student, "mdm_removed", true, false, false)
			observeDeviceCondition(ctx, d.id, d.student, "device_removed", true, false, false)
			offline := now.Sub(d.contact) >= 5*time.Minute
			_, err = ObserveIncident(ctx, IncidentObservation{Type: "device_offline", DeviceID: &d.id, StudentID: &d.student, At: now, Since: &d.contact, Healthy: !offline, Impacted: offline, Details: map[string]any{"contact_reference": d.contact, "last_management_checkin": d.lastManagement, "last_dns_at": d.lastDNS, "enrolled_at": d.enrolled, "detector_grace_seconds": 300, "device_removed": false}})
			if err != nil {
				return err
			}
			var health ProtectionHealth
			freshHealth := d.reported != nil && incidentEvidenceFresh(now, *d.reported) && json.Unmarshal(d.health, &health) == nil
			if freshHealth {
				observeProtectionIncidentsAt(ctx, d.id, d.student, health, now, *d.reported)
			}
			if err := expireDeviceIncidentEvidence(ctx, d.id, d.student, now); err != nil {
				return err
			}
			if !offline {
				missing := now.Sub(d.dns) >= 3*time.Minute
				applicable := !freshHealth || health.DNSProtection != "degraded"
				// Existing iOS enrollment/recovery warmup remains authoritative.
				if missing {
					info, e := loadDNSGraceInfo(ctx, d.id)
					if e != nil {
						return e
					}
					applicable = applicable && !dnsWarmupActive(info, now)
				}
				_, err = ObserveIncident(ctx, IncidentObservation{Type: "dns_missing", DeviceID: &d.id, StudentID: &d.student, At: now, Unavailable: !applicable, Healthy: !missing, Impacted: missing, Details: map[string]any{"dns_reference": d.dns, "contact_reference": d.contact, "last_management_checkin": d.lastManagement, "last_dns_at": d.lastDNS, "enrolled_at": d.enrolled, "detector_grace_seconds": 180, "device_removed": false, "contact_recent": !offline, "fresh_health": freshHealth, "dns_protection": health.DNSProtection}})
				if err != nil {
					return err
				}
			}
			if d.userState == "foreground" || d.userState == "background" {
				observeDeviceCondition(ctx, d.id, d.student, "android_user_switch", d.userState == "foreground", false, false)
			}
			// Root all absence children through the catalog policy. Existing children
			// become unevaluable offline, so their grace cannot include that interval.
			if offline {
				for kind, policy := range incidentCatalog {
					if !policy.offlineDependent() {
						continue
					}
					if _, err := ObserveIncident(ctx, IncidentObservation{Type: kind, DeviceID: &d.id, StudentID: &d.student, At: now, Unavailable: true}); err != nil {
						return err
					}
				}
			}
			if err := reconcileVPNIncidentRoots(ctx, d.id); err != nil {
				return err
			}
		}
	}
	if err := projectCompletedUserSwitches(ctx, nil); err != nil {
		return err
	}
	if err := ReconcileSystemIncidents(ctx); err != nil {
		return err
	}
	if err := ReconcileDNSBackendIncidents(ctx); err != nil {
		return err
	}
	return CleanupIncidents(ctx, time.Now().UTC())
}

func CleanupIncidents(ctx context.Context, now time.Time) error {
	// Completed records only, and never remove a root still needed by a live child.
	_, err := dbForContext(ctx).Exec(ctx, `DELETE FROM incidents WHERE id IN(SELECT i.id FROM incidents i WHERE i.resolved_at<$1 AND NOT EXISTS(SELECT 1 FROM incidents c WHERE c.root_id=i.id AND c.resolved_at IS NULL) ORDER BY i.resolved_at LIMIT 1000)`, now.Add(-30*24*time.Hour))
	if err != nil {
		return err
	}
	_, err = dbForContext(ctx).Exec(ctx, `DELETE FROM alerts WHERE id IN(SELECT id FROM alerts WHERE triggered_at<$1 ORDER BY triggered_at LIMIT 1000)`, now.Add(-30*24*time.Hour))
	if err != nil {
		return err
	}
	_, err = dbForContext(ctx).Exec(ctx, `DELETE FROM incident_observation_receipts WHERE source_key IN(SELECT r.source_key FROM incident_observation_receipts r WHERE r.observed_at<$1 AND NOT EXISTS(SELECT 1 FROM incidents i WHERE i.id=r.incident_id AND i.resolved_at IS NULL) ORDER BY r.observed_at LIMIT 1000)`, now.Add(-30*24*time.Hour))
	return err
}

// RecordCorrelatedImpact attaches proven shared-failure impact. Callers must use
// a stable root key supported by shared evidence, never merely simultaneous silence.
func RecordCorrelatedImpact(ctx context.Context, root uuid.UUID, device, student uuid.UUID, healthy, impacted bool) error {
	return recordCorrelatedImpacts(ctx, root, []correlatedImpact{{device, student, healthy, impacted}})
}

type correlatedImpact struct {
	device, student   uuid.UUID
	healthy, impacted bool
}

func recordCorrelatedImpacts(ctx context.Context, root uuid.UUID, updates []correlatedImpact) error {
	if len(updates) == 0 {
		return nil
	}
	devices, students := []uuid.UUID{}, []uuid.UUID{}
	healthy, impacted := []bool{}, []bool{}
	for _, u := range updates {
		devices = append(devices, u.device)
		students = append(students, u.student)
		healthy = append(healthy, u.healthy)
		impacted = append(impacted, u.impacted)
	}
	changed := false
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		var audience string
		if err := tx.QueryRow(ctx, `SELECT audience FROM incidents WHERE id=$1 AND resolved_at IS NULL FOR UPDATE`, root).Scan(&audience); err != nil {
			return err
		}
		if audience == "teacher" {
			return uuidError("system root required")
		}
		var valid int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM unnest($1::uuid[],$2::uuid[]) v(device_id,student_id) JOIN devices d ON d.id=v.device_id AND d.student_id=v.student_id`, devices, students).Scan(&valid); err != nil {
			return err
		}
		if valid != len(updates) {
			return uuidError("device ownership mismatch")
		}
		tag, err := tx.Exec(ctx, `INSERT INTO incident_affected(incident_id,device_id,student_id,first_seen_at,recovered_at,impacted)
   SELECT $1,v.device_id,v.student_id,now(),CASE WHEN v.healthy THEN now() END,v.impacted FROM unnest($2::uuid[],$3::uuid[],$4::boolean[],$5::boolean[]) v(device_id,student_id,healthy,impacted)
   ON CONFLICT(incident_id,device_id) DO UPDATE SET recovered_at=excluded.recovered_at,impacted=excluded.impacted WHERE (incident_affected.recovered_at IS NULL) IS DISTINCT FROM (excluded.recovered_at IS NULL) OR incident_affected.impacted IS DISTINCT FROM excluded.impacted`, root, devices, students, healthy, impacted)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		changed = true
		if err = incidentEvent(ctx, tx, root, time.Now(), "impact_changed", map[string]any{}, true); err != nil {
			return err
		}
		var i Incident
		if err = scanIncident(tx.QueryRow(ctx, `SELECT `+incidentColumns+` FROM incidents i WHERE i.id=$1`, root), &i); err != nil {
			return err
		}
		var impact bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_affected WHERE incident_id=$1 AND recovered_at IS NULL AND impacted)`, root).Scan(&impact); err != nil {
			return err
		}
		severity := "warning"
		if impact {
			severity = "critical"
		}
		old := stringValue(i.DevSeverity)
		i.Impacted = impact
		i.DevSeverity = &severity
		i.Version++
		if _, err = tx.Exec(ctx, `UPDATE incidents SET impacted=$2,dev_severity=$3,version=$4,teacher_severity=CASE WHEN audience='both' THEN CASE WHEN $2 THEN 'warning' ELSE 'info' END ELSE teacher_severity END,requires_attention=CASE WHEN audience='both' THEN $2 ELSE requires_attention END WHERE id=$1`, root, impact, severity, i.Version); err != nil {
			return err
		}
		if old != severity {
			if err = incidentEvent(ctx, tx, root, time.Now(), "severity_changed", map[string]any{"dev_severity": severity}, false); err != nil {
				return err
			}
			if severity == "critical" {
				return queueIncidentPush(ctx, tx, i, incidentCatalog[i.Type], "impact_escalation")
			}
		}
		return nil
	})
	if err == nil && changed {
		broadcastIncident(ctx, root)
	}
	return err
}

type uuidError string

func (e uuidError) Error() string { return string(e) }

func markDeviceRemoved(ctx context.Context, device, student uuid.UUID, source string) error {
	// Persist the terminal signal before incident delivery. The worker retries
	// current-state detection after a crash; no FCM call participates in enrollment.
	var removedAt time.Time
	err := dbForContext(ctx).QueryRow(ctx, `UPDATE devices SET removed_at=COALESCE(removed_at,now()),status='removed',incident_removal_source=CASE WHEN removed_at IS NULL THEN $3 ELSE COALESCE(incident_removal_source,$3) END WHERE id=$1 AND student_id=$2 RETURNING removed_at,incident_removal_source`, device, student, source).Scan(&removedAt, &source)
	if err != nil {
		return err
	}
	deviceToStudentCache.Delete(device)
	SetDevMode(device, false)
	if err = closeRemovedDeviceIncidents(ctx, device); err != nil {
		return err
	}
	kind := "device_removed"
	confirmed := false
	if source == "mdm checkout" {
		kind = "mdm_removed"
		confirmed = true
	}
	_, err = ObserveIncident(ctx, IncidentObservation{Type: kind, DeviceID: &device, StudentID: &student, Confirmed: confirmed, Impacted: confirmed, Since: &removedAt, OccurrenceKey: "removal:" + device.String() + ":" + removedAt.UTC().Format(time.RFC3339Nano)})
	return err
}

func closeRemovedDeviceIncidents(ctx context.Context, device uuid.UUID) error {
	var ids []uuid.UUID
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		rows, err := tx.Query(ctx, `UPDATE incidents SET state='resolved',resolved_at=now(),last_seen_at=now(),version=version+1 WHERE device_id=$1 AND resolved_at IS NULL AND type NOT IN ('mdm_removed','device_removed','ios_restricted_app_installed') RETURNING id`, device)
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
			if err = incidentEvent(ctx, tx, id, time.Now(), "resolved", map[string]any{"reason": "monitoring_ended"}, true); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		broadcastIncident(ctx, id)
	}
	return nil
}
