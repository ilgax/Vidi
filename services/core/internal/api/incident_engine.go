package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var incidentsActive atomic.Bool

// ActivateIncidents is called once, after additive migrations and before serving
// requests. Old writers are fenced in PostgreSQL, including old rolling replicas.
func ActivateIncidents(ctx context.Context) error {
	_, err := dbForContext(ctx).Exec(ctx, `UPDATE incident_control SET enabled=true, enabled_at=COALESCE(enabled_at,now()) WHERE singleton`)
	if err == nil {
		incidentsActive.Store(true)
	}
	return err
}

type IncidentObservation struct {
	OccurrenceKey                string // Idempotency key for a positively observed discrete event.
	Type                         string
	Key                          string // stable shared-failure identity, never a per-token key
	Component                    string
	StudentID, DeviceID          *uuid.UUID
	At                           time.Time
	Since                        *time.Time
	EvidenceAt                   *time.Time // Source observation time; replaying telemetry cannot renew freshness.
	Unavailable                  bool       // Unknown is neither a failure nor healthy recovery evidence.
	Healthy, Impacted, Confirmed bool
	RecoveryEvent                string
	ResolutionReason             string // Typed, snapshot-source lifecycle reason.
	Reevaluate                   bool   // Recompute presentation without creating or restamping evidence.
	Details                      map[string]any
}

type Incident struct {
	AccessRequestID   *uuid.UUID      `json:"access_request_id,omitempty"`
	ID                uuid.UUID       `json:"id"`
	Type              string          `json:"type"`
	Audience          string          `json:"audience"`
	Component         string          `json:"component"`
	StudentID         *uuid.UUID      `json:"student_id"`
	DeviceID          *uuid.UUID      `json:"device_id"`
	Severity          string          `json:"severity"`
	TeacherSeverity   *string         `json:"-"`
	DevSeverity       *string         `json:"-"`
	State             string          `json:"state"`
	RequiresAttention bool            `json:"requires_attention"`
	FirstSeenAt       time.Time       `json:"first_seen_at"`
	LastSeenAt        time.Time       `json:"last_seen_at"`
	HealthySince      *time.Time      `json:"healthy_since"`
	MonitoredSince    *time.Time      `json:"-"`
	ResolvedAt        *time.Time      `json:"resolved_at"`
	OccurrenceCount   int             `json:"occurrence_count"`
	RecoveryCount     int             `json:"recovery_count"`
	Impacted          bool            `json:"impacted"`
	Confirmed         bool            `json:"-"`
	Suppressed        bool            `json:"suppressed"`
	SuppressionReason string          `json:"suppression_reason"`
	RootID            *uuid.UUID      `json:"root_id"`
	Details           json.RawMessage `json:"details,omitempty"`
	Version           int64           `json:"version"`
	Acknowledged      bool            `json:"acknowledged"`
	StudentName       string          `json:"student_name"`
	DeviceName        string          `json:"device_name"`
	AffectedCount     int             `json:"affected_count"`

	Interval      *UserSwitchInterval      `json:"interval,omitempty"`
	AppCompliance *IOSComplianceProjection `json:"app_compliance,omitempty"`
}

const incidentColumns = `i.id,i.type,i.audience,i.component,i.student_id,i.device_id,i.teacher_severity,i.dev_severity,i.state,i.requires_attention,i.first_seen_at,i.last_seen_at,i.healthy_since,i.resolved_at,i.occurrence_count,i.recovery_count,i.impacted,i.confirmed,i.suppressed,i.suppression_reason,i.root_id,i.details,i.version,i.monitored_since`

func scanIncident(row pgx.Row, i *Incident, extra ...any) error {
	args := []any{&i.ID, &i.Type, &i.Audience, &i.Component, &i.StudentID, &i.DeviceID, &i.TeacherSeverity, &i.DevSeverity, &i.State, &i.RequiresAttention, &i.FirstSeenAt, &i.LastSeenAt, &i.HealthySince, &i.ResolvedAt, &i.OccurrenceCount, &i.RecoveryCount, &i.Impacted, &i.Confirmed, &i.Suppressed, &i.SuppressionReason, &i.RootID, &i.Details, &i.Version, &i.MonitoredSince}
	return row.Scan(append(args, extra...)...)
}

func incidentEvent(ctx context.Context, tx sqlExecutor, id uuid.UUID, at time.Time, kind string, details any, teacher bool) error {
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO incident_events(incident_id,kind,occurred_at,details,teacher_visible) VALUES($1,$2,$3,$4,$5)`, id, kind, at, payload, teacher)
	return err
}

func ObserveIncident(ctx context.Context, o IncidentObservation) (uuid.UUID, error) {
	if (o.Type == managedProfileIncident || o.Type == bootstrapProfileIncident) && o.Reevaluate {
		return uuid.Nil, nil
	}
	c, ok := incidentCatalog[o.Type]
	if !ok {
		return uuid.Nil, fmt.Errorf("unknown incident type")
	}
	if o.Type == iosComplianceIncident {
		if app, ok := o.Details["app_compliance"].(IOSComplianceProjection); ok && app.Remediation != nil && app.Remediation.Exhausted && app.Remediation.CompletedAt == nil {
			c.ScheduleAware = false
		}
	}
	if o.At.IsZero() {
		o.At = time.Now().UTC()
	}
	retiringVPN := vpnMonitoringIncident(o.Type) && o.Healthy && o.ResolutionReason == "monitoring_ended"
	retiringHost := operationsHostIncident(o.Type) && o.Healthy && o.ResolutionReason == "monitoring_ended"
	if o.ResolutionReason != "" && !retiringVPN && !retiringHost && (o.Type != iosComplianceIncident || !oneOf(o.ResolutionReason, "app_absent", "restriction_no_longer_applies", "monitoring_ended")) {
		return uuid.Nil, fmt.Errorf("invalid incident resolution reason")
	}
	if c.Tamper && !o.Healthy && !o.Confirmed {
		return uuid.Nil, nil
	}
	// Retiring an inapplicable snapshot episode is not a healthy device report.
	retiringCompliance := retiringVPN || retiringHost || (o.Type == iosComplianceIncident && o.Healthy && oneOf(o.ResolutionReason, "restriction_no_longer_applies", "monitoring_ended"))
	if retiringVPN || retiringHost {
		c.Stability = 0 // An authorized monitoring end does not establish healthy recovery.
	}
	if o.DeviceID != nil && IsDevMode(ctx, *o.DeviceID) && !retiringCompliance && o.Type != "app_access_request" {
		return uuid.Nil, nil
	}
	if on, err := IsMaintenanceMode(ctx); err != nil {
		return uuid.Nil, err
	} else if on && !retiringCompliance && o.Type != "app_access_request" {
		return uuid.Nil, nil
	}
	if o.Component == "" {
		o.Component = c.Component
	}
	key := o.Type + ":" + o.Key
	if o.Key == "" {
		if o.DeviceID != nil {
			key = o.Type + ":" + o.DeviceID.String()
		} else {
			key = o.Type + ":" + o.Component
		}
	}
	suppressed, reason := false, ""
	pref := IncidentPreference{Visible: true}
	if o.StudentID != nil && c.Audience != "dev" {
		if c.Absence || c.ScheduleAware {
			active, err := isStudentInActiveHoursAt(ctx, *o.StudentID, o.At)
			if err != nil {
				return uuid.Nil, err
			}
			if !active {
				suppressed = true
				reason = "schedule"
			}
		}
		var raw []byte
		err := dbForContext(ctx).QueryRow(ctx, `SELECT p.settings FROM incident_preferences p JOIN users s ON s.created_by=p.user_id WHERE s.id=$1 AND p.type=$2`, *o.StudentID, o.Type).Scan(&raw)
		if err == nil {
			if err = json.Unmarshal(raw, &pref); err != nil {
				return uuid.Nil, err
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, err
		}
		if !c.Tamper && o.Type != "app_access_request" {
			var muted bool
			err = dbForContext(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_mutes m JOIN users s ON s.id=m.student_id AND s.created_by=m.user_id WHERE m.student_id=$1 AND m.until_at>$2)`, *o.StudentID, o.At).Scan(&muted)
			if err != nil {
				return uuid.Nil, err
			}
			if muted && reason != "schedule" {
				suppressed = true
				reason = "mute"
			}
		}
	}
	if c.Configurable && validateIncidentPreference(c, pref) == nil {
		if pref.GraceSeconds != nil {
			c.WarningAfter = *pref.GraceSeconds
		}
		if pref.AttentionSeconds != nil {
			c.AttentionAfter = *pref.AttentionSeconds
		}
		if pref.RepeatThreshold != nil {
			c.RepeatThreshold = *pref.RepeatThreshold
		}
	}
	var current Incident
	var changedChildren []uuid.UUID
	changed := false
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		if o.DeviceID != nil {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7243))`, o.DeviceID.String()); err != nil {
				return err
			}
		}
		// The advisory lock is acquired in its own statement so READ COMMITTED takes
		// a fresh snapshot after a concurrent creator has committed.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7242))`, key); err != nil {
			return err
		}
		if o.OccurrenceKey != "" {
			var previous *uuid.UUID
			err := tx.QueryRow(ctx, `SELECT incident_id FROM incident_observation_receipts WHERE source_key=$1`, o.OccurrenceKey).Scan(&previous)
			if err == nil {
				if previous != nil {
					current.ID = *previous
				}
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		err := scanIncident(tx.QueryRow(ctx, `SELECT `+incidentColumns+` FROM incidents i WHERE dedup_key=$1 AND resolved_at IS NULL FOR UPDATE`, key), &current)
		created := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !created {
			return err
		}
		var offlineRoot *uuid.UUID
		var rearmedAt *time.Time
		if c.offlineDependent() && o.DeviceID != nil {
			var rootID uuid.UUID
			var resolvedAt *time.Time
			err := tx.QueryRow(ctx, `SELECT id,healthy_since,resolved_at FROM incidents WHERE device_id=$1 AND type='device_offline' ORDER BY first_seen_at DESC LIMIT 1`, *o.DeviceID).Scan(&rootID, &rearmedAt, &resolvedAt)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil && rearmedAt == nil && resolvedAt == nil {
				offlineRoot = &rootID
			}
		}
		if c.EvidenceClass == EvidenceFresh {
			if previous := incidentEvidenceTime(current.Details); previous != nil && o.EvidenceAt != nil && o.EvidenceAt.Before(*previous) {
				return nil // An older worker snapshot cannot overwrite newer evidence.
			}
			if o.Reevaluate && o.Unavailable {
				// The expiry scan may race a new authenticated report.
				if at := incidentEvidenceTime(current.Details); at != nil && incidentEvidenceFresh(o.At, *at) {
					return nil
				}
			}
			if o.EvidenceAt == nil && o.Reevaluate {
				o.EvidenceAt = incidentEvidenceTime(current.Details)
				if o.EvidenceAt == nil {
					o.Unavailable = true
				}
			}
			if o.EvidenceAt == nil {
				at := o.At
				o.EvidenceAt = &at
			}
			o.Unavailable = o.Unavailable || !incidentEvidenceFresh(o.At, *o.EvidenceAt)
		}
		if created && (o.Healthy || o.Reevaluate || o.Unavailable || offlineRoot != nil) {
			return nil
		}
		if !created && o.At.Before(current.LastSeenAt) {
			return nil
		}
		old := current
		events := []string{}
		var decisionElapsed time.Duration
		var decisionSchedules []map[string]any
		decisionRepetitions := 0
		if created {
			first := o.At
			if c.EvidenceClass != EvidenceFresh && o.Since != nil && o.Since.Before(first) {
				first = *o.Since
			}
			if rearmedAt != nil && first.Before(*rearmedAt) {
				first = *rearmedAt
			}
			current = Incident{MonitoredSince: &first, ID: uuid.New(), Type: o.Type, Audience: c.Audience, Component: o.Component, StudentID: o.StudentID, DeviceID: o.DeviceID, State: "detected", FirstSeenAt: first, LastSeenAt: o.At, OccurrenceCount: 1, Version: 1}
			events = append(events, "detected")
		}
		if c.offlineDependent() {
			current.RootID = offlineRoot
			if rearmedAt != nil && current.MonitoredSince != nil && current.MonitoredSince.Before(*rearmedAt) {
				at := *rearmedAt
				current.MonitoredSince = &at
			}
		}
		if c.EvidenceClass == EvidenceFresh && current.RootID != nil {
			// Earlier versions rooted DNS degradation under offline as well. Retire
			// only that obsolete relation, preserving explicit backend/VPN roots.
			var legacyOfflineRoot bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incidents WHERE id=$1 AND type='device_offline')`, *current.RootID).Scan(&legacyOfflineRoot); err != nil {
				return err
			}
			if legacyOfflineRoot {
				current.RootID = nil
			}
		}
		if c.EvidenceClass == EvidenceAbsence && stringValue(current.TeacherSeverity) == "critical" {
			severity := "warning"
			current.TeacherSeverity = &severity
		}
		if c.EvidenceClass == EvidenceFresh && !created {
			previous := incidentEvidenceTime(old.Details)
			if previous == nil || o.EvidenceAt.Sub(*previous) > incidentEvidenceTTL || current.MonitoredSince == nil {
				at := o.At
				current.MonitoredSince = &at
				current.HealthySince = nil
			}
		}
		unavailable := o.Unavailable || offlineRoot != nil
		if unavailable {
			current.MonitoredSince, current.HealthySince = nil, nil
			current.Suppressed, current.RequiresAttention = true, false
			current.SuppressionReason = "evidence_unavailable"
			if offlineRoot != nil {
				current.SuppressionReason = "device_offline"
			}
			if c.Audience != "dev" {
				severity := "info"
				current.TeacherSeverity = &severity
			}
			current.State = "detected"
		} else if o.Healthy {
			if current.SuppressionReason == "evidence_unavailable" || current.SuppressionReason == "device_offline" {
				current.Suppressed, current.SuppressionReason = suppressed, reason
			}
			if current.HealthySince == nil {
				v := o.At
				current.HealthySince = &v
				event := "monitoring_restored"
				if o.ResolutionReason != "" {
					event = o.ResolutionReason
				}
				events = append(events, event)
			}
			current.Impacted = false
			if c.Audience != "teacher" {
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_affected WHERE incident_id=$1 AND recovered_at IS NULL AND impacted)`, current.ID).Scan(&current.Impacted); err != nil {
					return err
				}
				severity := "warning"
				if current.Impacted {
					severity = "critical"
				}
				current.DevSeverity = &severity
			}
			if !current.Impacted && o.At.Sub(*current.HealthySince) >= time.Duration(c.Stability)*time.Second {
				current.State = "resolved"
				v := o.At
				current.ResolvedAt = &v
				events = append(events, "resolved")
			}
		} else {
			if current.HealthySince != nil {
				current.OccurrenceCount++
				current.HealthySince = nil
				at := o.At
				current.MonitoredSince = &at
				events = append(events, "recurrence")
			}
			current.Impacted = o.Impacted
			current.Confirmed = o.Confirmed
			repetitions := 1
			if !created {
				if err := tx.QueryRow(ctx, `SELECT count(*)+1 FROM incident_events WHERE incident_id=$1 AND kind='recurrence' AND occurred_at >= $2`, current.ID, o.At.Add(-time.Duration(c.RepeatWindow)*time.Second)).Scan(&repetitions); err != nil {
					return err
				}
				if old.HealthySince != nil {
					repetitions++ // This recurrence is appended after the decision.
				}
			}
			elapsed := o.At.Sub(current.FirstSeenAt)
			if current.MonitoredSince != nil {
				elapsed = o.At.Sub(*current.MonitoredSince)
			}
			if c.EvidenceClass == EvidenceAbsence {
				if current.MonitoredSince == nil {
					at := o.At
					current.MonitoredSince = &at
				}
				elapsed = o.At.Sub(*current.MonitoredSince)
				if o.StudentID != nil {
					var err error
					elapsed, err = incidentMonitoredDuration(ctx, *o.StudentID, *current.MonitoredSince, o.At, &decisionSchedules)
					if err != nil {
						return err
					}
				}
			} else if c.Absence || c.ScheduleAware {
				if reason == "schedule" {
					current.MonitoredSince = nil
					elapsed = 0
				} else {
					if current.MonitoredSince == nil {
						at := o.At
						current.MonitoredSince = &at
					}
					elapsed = o.At.Sub(*current.MonitoredSince)
				}
			}
			severity, attention := incidentDecision(c, elapsed, o.Impacted, o.Confirmed, repetitions)
			decisionElapsed, decisionRepetitions = elapsed, repetitions
			if severity == "warning" && pref.WarningAttention != nil && c.Configurable {
				attention = attention && *pref.WarningAttention
			}
			if severity != "critical" && !pref.Visible && c.Configurable && !suppressed {
				suppressed = true
				reason = "preference"
			}
			if o.Type == iosComplianceIncident {
				if app, ok := o.Details["app_compliance"].(IOSComplianceProjection); ok && app.Remediation != nil && app.Remediation.CompletedAt == nil {
					attention = app.Remediation.Exhausted
				}
			}
			current.RequiresAttention = attention
			current.Suppressed = suppressed
			current.SuppressionReason = reason
			if c.Audience != "dev" {
				current.TeacherSeverity = &severity
			}
			if c.Audience != "teacher" {
				devSeverity := "warning"
				if o.Impacted {
					devSeverity = "critical"
				}
				current.DevSeverity = &devSeverity
			}
			if severity != "info" {
				current.State = "active"
			} else {
				current.State = "detected"
			}
			if o.RecoveryEvent == "recovery_started" || o.RecoveryEvent == "recovery_attempted" {
				current.State = "recovering"
				current.RecoveryCount++
			}
			if o.RecoveryEvent != "" && o.RecoveryEvent != "recovery_started" && o.RecoveryEvent != "recovery_attempted" && o.RecoveryEvent != "recovery_succeeded" && o.RecoveryEvent != "recovery_failed" {
				return fmt.Errorf("invalid recovery event")
			}
			if o.RecoveryEvent != "" {
				events = append(events, o.RecoveryEvent)
			}
		}
		if !created {
			if !sameIncidentID(old.RootID, current.RootID) {
				events = append(events, "correlation_changed")
			}
			if old.State != current.State {
				events = append(events, "state_changed")
			}
			if stringValue(old.TeacherSeverity) != stringValue(current.TeacherSeverity) || stringValue(old.DevSeverity) != stringValue(current.DevSeverity) {
				events = append(events, "severity_changed")
			}
			if old.Suppressed != current.Suppressed || old.SuppressionReason != current.SuppressionReason {
				events = append(events, "suppression_changed")
			}
			if old.Impacted != current.Impacted {
				events = append(events, "impact_changed")
			}
		}
		if o.Type == "device_removed" && created {
			current.State = "resolved"
			at := o.At
			current.ResolvedAt = &at
			events = append(events, "resolved")
		}
		// Identical check-ins do not write incident rows or append timeline entries.
		detailsChanged := (o.Type == iosComplianceIncident && remediationDetailsChanged(old.Details, o.Details)) || o.Type == runnerDiskPressure || (o.Type == "mdm_pipeline_failure" && mdmFailureCountChanged(old.Details, o.Details)) || backgroundWorkCountChanged(o.Type, old.Details, o.Details)
		evidenceChanged := c.EvidenceClass == EvidenceFresh && !o.Reevaluate && !sameIncidentTime(incidentEvidenceTime(old.Details), o.EvidenceAt)
		if !detailsChanged && !evidenceChanged && len(events) == 0 && old.RequiresAttention == current.RequiresAttention && sameIncidentTime(old.MonitoredSince, current.MonitoredSince) && (o.Reevaluate || (o.Type != iosComplianceIncident && o.At.Sub(old.LastSeenAt) < 5*time.Minute)) {
			return nil
		}
		current.LastSeenAt = o.At
		if o.Reevaluate {
			current.LastSeenAt = old.LastSeenAt
		}
		if !created {
			current.Version++
		}
		details := o.Details
		if details == nil {
			details = map[string]any{}
		}
		if c.EvidenceClass == EvidenceFresh {
			copyDetails := make(map[string]any, len(details)+1)
			for key, value := range details {
				copyDetails[key] = value
			}
			if unavailable && o.Reevaluate {
				copyDetails["evidence_observed_at"] = incidentEvidenceTime(old.Details)
			} else {
				copyDetails["evidence_observed_at"] = o.EvidenceAt
			}
			details = copyDetails
		}
		payload, err := json.Marshal(details)
		if err != nil {
			return err
		}
		if !sameIncidentID(old.RootID, current.RootID) {
			if _, err = tx.Exec(ctx, `UPDATE incidents SET root_id=$2 WHERE id=$1`, current.ID, current.RootID); err != nil {
				return err
			}
		}
		if len(payload) > 16384 {
			return fmt.Errorf("incident diagnostics too large")
		}
		current.Details = payload
		if created {
			_, err = tx.Exec(ctx, `INSERT INTO incidents(id,dedup_key,type,audience,component,student_id,device_id,teacher_severity,dev_severity,state,requires_attention,first_seen_at,last_seen_at,occurrence_count,impacted,confirmed,suppressed,suppression_reason,details,recovery_count,healthy_since,resolved_at,monitored_since) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`, current.ID, key, current.Type, current.Audience, current.Component, current.StudentID, current.DeviceID, current.TeacherSeverity, current.DevSeverity, current.State, current.RequiresAttention, current.FirstSeenAt, current.LastSeenAt, current.OccurrenceCount, current.Impacted, current.Confirmed, current.Suppressed, current.SuppressionReason, current.Details, current.RecoveryCount, current.HealthySince, current.ResolvedAt, current.MonitoredSince)
		} else {
			_, err = tx.Exec(ctx, `UPDATE incidents SET teacher_severity=$2,dev_severity=$3,state=$4,requires_attention=$5,last_seen_at=$6,healthy_since=$7,resolved_at=$8,occurrence_count=$9,recovery_count=$10,impacted=$11,confirmed=$12,suppressed=$13,suppression_reason=$14,details=$15,version=$16,monitored_since=$17 WHERE id=$1`, current.ID, current.TeacherSeverity, current.DevSeverity, current.State, current.RequiresAttention, current.LastSeenAt, current.HealthySince, current.ResolvedAt, current.OccurrenceCount, current.RecoveryCount, current.Impacted, current.Confirmed, current.Suppressed, current.SuppressionReason, current.Details, current.Version, current.MonitoredSince)
		}
		if err != nil {
			return err
		}
		if o.Type == "device_offline" && !o.Healthy && !o.Unavailable {
			if err := rootOfflineIncidentChildren(ctx, tx, current, o.At, &changedChildren); err != nil {
				return err
			}
		}
		if o.OccurrenceKey != "" {
			if _, err = tx.Exec(ctx, `INSERT INTO incident_observation_receipts(source_key,incident_id,observed_at) VALUES($1,$2,$3)`, o.OccurrenceKey, current.ID, o.At); err != nil {
				return err
			}
		}
		for _, kind := range events {
			if err = incidentEvent(ctx, tx, current.ID, o.At, kind, map[string]any{"state": current.State, "teacher_severity": current.TeacherSeverity, "dev_severity": current.DevSeverity}, true); err != nil {
				return err
			}
		}
		if len(events) > 0 {
			snapshot := incidentDecisionSnapshot(o, c, current, decisionElapsed, decisionRepetitions, pref)
			snapshot["schedules"] = decisionSchedules
			snapshot["decision_events"] = events
			if err = incidentEvent(ctx, tx, current.ID, o.At, "decision_snapshot", snapshot, false); err != nil {
				return err
			}
		}
		pushReason := ""
		if created {
			pushReason = "created"
		} else if stringValue(old.DevSeverity) == "warning" && stringValue(current.DevSeverity) == "critical" {
			pushReason = "impact_escalation"
		}
		if pushReason != "" {
			if err = queueIncidentPush(ctx, tx, current, c, pushReason); err != nil {
				return err
			}
		}
		changed = true
		return nil
	})
	if err == nil && changed {
		broadcastIncident(ctx, current.ID)
		for _, id := range changedChildren {
			broadcastIncident(ctx, id)
		}
	}
	return current.ID, err
}

func stringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func sameIncidentTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
func observeDeviceCondition(ctx context.Context, device, student uuid.UUID, kind string, healthy, impact, confirmed bool) {
	_, err := ObserveIncident(ctx, IncidentObservation{Type: kind, StudentID: &student, DeviceID: &device, Healthy: healthy, Impacted: impact, Confirmed: confirmed})
	if err != nil {
		slog.Error("incident observation failed", "type", kind, "device_id", device, "err", err)
	}
}
