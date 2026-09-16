package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
)

// RecordBlackbox records low-volume diagnostic transitions, never query bodies
// or credentials. Database constraints enforce a flat metadata allowlist.
// Call outside an in-flight device transaction; transaction-owned state changes
// are captured by the database trigger instead.
func RecordBlackbox(ctx context.Context, device uuid.UUID, category, kind, severity string, metadata map[string]any) {
	if device == uuid.Nil {
		return
	}
	payload, err := json.Marshal(safeIncidentEvidence(metadata))
	if err == nil {
		_, err = dbForContext(ctx).Exec(ctx, `INSERT INTO device_blackbox_events(device_id,student_id,service,category,event_type,severity,metadata) VALUES($1,COALESCE((SELECT student_id FROM devices WHERE id=$1),(SELECT student_id FROM enrollment_tokens WHERE pre_device_id=$1 ORDER BY created_at DESC LIMIT 1)),'core',$2,$3,$4,$5)`, device, category, kind, severity, payload)
	}
	if err != nil {
		slog.Warn("blackbox capture failed", "service", "core", "event_type", kind, "device_id", device, "err", err)
	}
}

func CleanupBlackbox(ctx context.Context, now time.Time) error {
	// Drain expired rows in small transactions; a fixed time budget bounds each
	// hourly pass without imposing a lower deletion rate than active-device input.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		result, err := db.Pool.Exec(ctx, `DELETE FROM device_blackbox_events WHERE id IN (SELECT id FROM device_blackbox_events WHERE occurred_at<$1 ORDER BY occurred_at,id LIMIT 10000)`, now.UTC().Add(-30*24*time.Hour))
		if err != nil {
			return err
		}
		if result.RowsAffected() < 10000 {
			return nil
		}
	}
}

// Observation producers already normalize their values. Defense in depth keeps
// credential-shaped fields out of the immutable developer history as well.
func safeIncidentEvidence(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, item := range v {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "credential") || strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "challenge") || strings.Contains(lower, "authorization") || strings.Contains(lower, "private_key") || strings.Contains(lower, "api_key") || strings.Contains(lower, "certificate") || strings.Contains(lower, "p12") || strings.Contains(lower, "pkcs12") || strings.Contains(lower, "ciphertext") || (strings.Contains(lower, "token") && !strings.HasSuffix(lower, "_id")) {
				continue
			}
			out[key] = safeIncidentEvidence(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for n, item := range v {
			out[n] = safeIncidentEvidence(item)
		}
		return out
	case string:
		if strings.Contains(strings.ToLower(v), "/dns-query/") {
			return "[redacted DNS URL]"
		}
		if strings.Contains(v, "-----BEGIN") || strings.HasPrefix(v, "Bearer ") {
			return "[redacted]"
		}
	}
	return value
}

func incidentDecisionSnapshot(o IncidentObservation, c IncidentType, current Incident, elapsed time.Duration, repetitions int, pref IncidentPreference) map[string]any {
	return map[string]any{
		"rule": o.Type, "rule_version": 2, "source_service": "core", "raised_at": o.At,
		"device_id": o.DeviceID, "student_id": o.StudentID, "incident_id": current.ID,
		"rule_configuration": c, "preferences": pref, "observed_elapsed_seconds": elapsed.Seconds(), "repetitions": repetitions,
		"since": o.Since, "monitored_since": current.MonitoredSince, "evidence_at": o.EvidenceAt,
		"unavailable": o.Unavailable, "healthy": o.Healthy, "impacted": o.Impacted, "confirmed": o.Confirmed,
		"teacher_severity": current.TeacherSeverity, "dev_severity": current.DevSeverity,
		"requires_attention": current.RequiresAttention, "state": current.State,
		"suppressed": current.Suppressed, "suppression_reason": current.SuppressionReason, "root_id": current.RootID,
		"observed_values": safeIncidentEvidence(o.Details),
	}
}
