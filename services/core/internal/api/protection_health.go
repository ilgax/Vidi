package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	protectionAlertType  = "protection_degraded"
	protectionAlertScore = 4
)

type ProtectionHealth struct {
	VPNRecovery   *VPNRecoveryHealth `json:"vpn_recovery,omitempty"`
	VPN           string             `json:"vpn"`
	DeviceAdmin   string             `json:"device_admin"`
	Notifications string             `json:"notifications"`

	// Android NotificationListenerService access. Empty is accepted for old clients.
	NotificationAccess string `json:"notification_access,omitempty"`
	FullScreenIntent   string `json:"full_screen_intent"`
	PrivateDNS         string `json:"private_dns"`
	UsageAccess        string `json:"usage_access,omitempty"`
	OverlayPermission  string `json:"overlay_permission,omitempty"`
	// Android DNS protection mode: "monitored" (Vidi DoH) or "degraded"
	// (emergency underlying-network fallback). Old clients omit the field;
	// empty means the device never reported it and legacy semantics apply.
	DNSProtection string `json:"dns_protection,omitempty"`
	// Coarse Android DNS diagnostics. These are optional so old clients and
	// existing persisted health records remain compatible; they never contain
	// domains, URLs, or DNS query contents.
	DNSProtectionDegradedReason     string `json:"dns_protection_degraded_reason,omitempty"`
	DNSProtectionDegradedDurationMS *int64 `json:"dns_protection_degraded_duration_ms,omitempty"`
	// Number of Android profiles associated with the current user, including
	// the current profile. A nil pointer means the client did not report it.
	AndroidProfileCount *int   `json:"android_profile_count,omitempty"`
	Overall             string `json:"overall"`
}

const (
	dnsProtectionMonitored = "monitored"
	dnsProtectionDegraded  = "degraded"
)

var dnsProtectionDegradedReasons = map[string]struct{}{
	"connect_timeout":         {},
	"read_timeout":            {},
	"call_timeout":            {},
	"connection_failure":      {},
	"tls_failure":             {},
	"http_408":                {},
	"http_5xx":                {},
	"malformed_response":      {},
	"oversized_response":      {},
	"missing_response_body":   {},
	"invalid_dns_transaction": {},
	"unreachable_endpoint":    {},
	"unknown":                 {},
}

func (h *ProtectionHealth) normalize() error {
	if h == nil {
		return nil
	}
	if err := h.VPNRecovery.normalize(); err != nil {
		return err
	}
	if !oneOf(h.VPN, "active", "inactive", "unknown") {
		return fmt.Errorf("invalid vpn health")
	}
	if !oneOf(h.DeviceAdmin, "active", "inactive") {
		return fmt.Errorf("invalid device admin health")
	}
	if !oneOf(h.Notifications, "allowed", "denied", "not_required") {
		return fmt.Errorf("invalid notification health")
	}
	if h.NotificationAccess != "" && !oneOf(h.NotificationAccess, "allowed", "denied", "unknown") {
		return fmt.Errorf("invalid notification access health")
	}
	if !oneOf(h.FullScreenIntent, "allowed", "denied", "not_required") {
		return fmt.Errorf("invalid full-screen intent health")
	}
	if !oneOf(h.PrivateDNS, "off", "opportunistic", "hostname", "unknown") {
		return fmt.Errorf("invalid private DNS health")
	}
	if h.UsageAccess != "" && !oneOf(h.UsageAccess, "allowed", "denied", "unknown") {
		return fmt.Errorf("invalid usage access health")
	}
	if h.OverlayPermission != "" && !oneOf(h.OverlayPermission, "allowed", "denied", "unknown") {
		return fmt.Errorf("invalid overlay permission health")
	}
	if h.DNSProtection != "" && !oneOf(h.DNSProtection, dnsProtectionMonitored, dnsProtectionDegraded) {
		return fmt.Errorf("invalid DNS protection health")
	}
	if h.DNSProtectionDegradedReason != "" {
		if _, ok := dnsProtectionDegradedReasons[h.DNSProtectionDegradedReason]; !ok {
			return fmt.Errorf("invalid DNS protection degraded reason")
		}
		if h.DNSProtection != dnsProtectionDegraded {
			return fmt.Errorf("DNS protection degraded reason requires degraded protection")
		}
	}
	if h.DNSProtectionDegradedDurationMS != nil {
		if *h.DNSProtectionDegradedDurationMS < 0 {
			return fmt.Errorf("invalid DNS protection degraded duration")
		}
		if h.DNSProtection != dnsProtectionDegraded {
			return fmt.Errorf("DNS protection degraded duration requires degraded protection")
		}
	}
	if h.AndroidProfileCount != nil && *h.AndroidProfileCount < 1 {
		return fmt.Errorf("invalid Android profile count")
	}
	if h.VPN == "active" &&
		h.DeviceAdmin == "active" &&
		h.Notifications != "denied" &&
		(h.NotificationAccess == "" || h.NotificationAccess == "allowed") &&
		h.FullScreenIntent != "denied" &&
		h.PrivateDNS == "off" &&
		(h.UsageAccess == "" || h.UsageAccess == "allowed") &&
		(h.OverlayPermission == "" || h.OverlayPermission == "allowed") &&
		// Emergency DNS fallback is unfiltered traffic: it must force the
		// overall protection signal to degraded. Omitted by old clients => no
		// new constraint.
		(h.DNSProtection == "" || h.DNSProtection == dnsProtectionMonitored) &&
		// Legacy clients omit the profile count. A reported count greater than
		// one means app-blocking coverage may be incomplete in another profile.
		(h.AndroidProfileCount == nil || *h.AndroidProfileCount == 1) &&
		(h.VPNRecovery == nil || (h.VPNRecovery.AlwaysOnState != "disabled" && !h.VPNRecovery.RepeatedInterruptions)) {
		h.Overall = "healthy"
	} else {
		h.Overall = "degraded"
	}
	return nil
}

func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

type protectionHealthChange struct {
	createdAlertID  *uuid.UUID
	resolvedAlertID *uuid.UUID
}

func persistProtectionHealth(
	ctx context.Context,
	deviceID uuid.UUID,
	health ProtectionHealth,
	reportedAt time.Time,
) (protectionHealthChange, error) {
	payload, err := json.Marshal(health)
	if err != nil {
		return protectionHealthChange{}, err
	}
	// The health payload is always persisted so the dashboard reflects the
	// device's real state. Alert creation/resolution is suppressed while dev
	// mode is active: the account has already been authorized to bypass
	// protection, so a degraded-health alarm would only create noise.
	//
	// dns_monitoring_resumed_at is the deterministic recovery grace: it is
	// stamped only when the persisted health transitions from degraded DNS
	// protection back to monitored (never on every heartbeat), so DNS logs
	// that land asynchronously after recovery cannot be misread as silence.
	// The expression reads the OLD persisted JSON from the row being updated
	// (protection_health) and the NEW payload ($1) so a degraded -> degraded
	// heartbeat preserves the timestamp, and an old client that omits the
	// field never fabricates a recovery transition.
	//
	// Parameter bindings are stable across every branch:
	//   $1 = new protection JSON payload
	//   $2 = reportedAt
	//   $3 = deviceID
	// The degraded-health branch additionally uses $4 alertID, $5 alertType,
	// $6 alertScore for the alert INSERT.
	dnsResumeExpr := `CASE
		WHEN COALESCE(protection_health->>'dns_protection', '') = 'degraded'
		 AND COALESCE($1::jsonb->>'dns_protection', '') = 'monitored'
		THEN $2
		ELSE dns_monitoring_resumed_at
	END`
	if IsDevMode(deviceID) || incidentsActive.Load() {
		if _, err := dbForContext(ctx).Exec(ctx,
			`UPDATE devices SET protection_health = $1, protection_health_reported_at = $2,
			       dns_monitoring_resumed_at = `+dnsResumeExpr+`
			 WHERE id = $3`,
			payload, reportedAt, deviceID,
		); err != nil {
			return protectionHealthChange{}, err
		}
		return protectionHealthChange{}, nil
	}

	var change protectionHealthChange
	if protectionNeedsAttention(health) {
		alertID := uuid.New()
		err := dbForContext(ctx).QueryRow(ctx,
			`WITH updated_device AS (
			     UPDATE devices
			     SET protection_health = $1, protection_health_reported_at = $2,
			         dns_monitoring_resumed_at = `+dnsResumeExpr+`
			     WHERE id = $3
			     RETURNING id
			 )
			 INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged)
			 SELECT $4, updated_device.id, $5, $6, $2, false
			 FROM updated_device
			 ON CONFLICT (device_id, type)
			 WHERE resolved_at IS NULL AND type = 'protection_degraded'
			 DO NOTHING
			 RETURNING id`,
			payload, reportedAt, deviceID,
			alertID, protectionAlertType, protectionAlertScore,
		).Scan(&alertID)
		switch {
		case err == nil:
			change.createdAlertID = &alertID
		case errors.Is(err, pgx.ErrNoRows):
		default:
			return protectionHealthChange{}, err
		}
	} else {
		var alertID uuid.UUID
		err := dbForContext(ctx).QueryRow(ctx,
			`WITH updated_device AS (
			     UPDATE devices
			     SET protection_health = $1, protection_health_reported_at = $2,
			         dns_monitoring_resumed_at = `+dnsResumeExpr+`
			     WHERE id = $3
			     RETURNING id
			 )
			 UPDATE alerts
			 SET resolved_at = $2
			 FROM updated_device
			 WHERE alerts.device_id = updated_device.id
			   AND type = 'protection_degraded'
			   AND resolved_at IS NULL
			 RETURNING alerts.id`,
			payload, reportedAt, deviceID,
		).Scan(&alertID)
		switch {
		case err == nil:
			change.resolvedAlertID = &alertID
		case errors.Is(err, pgx.ErrNoRows):
		default:
			return protectionHealthChange{}, err
		}
	}

	return change, nil
}

func broadcastDeviceHealth(
	ctx context.Context,
	studentID, deviceID uuid.UUID,
	health ProtectionHealth,
	reportedAt time.Time,
) {
	teacherID, ok := teacherIDForStudent(ctx, studentID)
	if !ok {
		return
	}
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(map[string]interface{}{
		"type": "device_health",
		"data": map[string]interface{}{
			"device_id":                     deviceID.String(),
			"protection_health":             health,
			"protection_health_reported_at": reportedAt.Format(time.RFC3339),
		},
	}))
}

func broadcastAlertResolved(
	ctx context.Context,
	studentID, deviceID, alertID uuid.UUID,
	resolvedAt time.Time,
) {
	broadcastAlertResolvedType(ctx, studentID, deviceID, alertID, protectionAlertType, resolvedAt)
}

func broadcastAlertResolvedType(
	ctx context.Context,
	studentID, deviceID, alertID uuid.UUID,
	alertType string,
	resolvedAt time.Time,
) {
	teacherID, ok := teacherIDForStudent(ctx, studentID)
	if !ok {
		return
	}
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(map[string]interface{}{
		"type": "alert_resolved",
		"data": map[string]interface{}{
			"id":          alertID.String(),
			"device_id":   deviceID.String(),
			"type":        alertType,
			"resolved_at": resolvedAt.Format(time.RFC3339),
		},
	}))
}

func teacherIDForStudent(ctx context.Context, studentID uuid.UUID) (uuid.UUID, bool) {
	var teacherID uuid.UUID
	if err := dbForContext(ctx).QueryRow(ctx,
		"SELECT created_by FROM users WHERE id = $1",
		studentID,
	).Scan(&teacherID); err != nil {
		return uuid.Nil, false
	}
	return teacherID, true
}
