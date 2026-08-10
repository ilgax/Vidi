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
	VPN               string `json:"vpn"`
	DeviceAdmin       string `json:"device_admin"`
	Notifications     string `json:"notifications"`
	FullScreenIntent  string `json:"full_screen_intent"`
	PrivateDNS        string `json:"private_dns"`
	UsageAccess       string `json:"usage_access,omitempty"`
	OverlayPermission string `json:"overlay_permission,omitempty"`
	Overall           string `json:"overall"`
}

func (h *ProtectionHealth) normalize() error {
	if h == nil {
		return nil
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
	if h.VPN == "active" &&
		h.DeviceAdmin == "active" &&
		h.Notifications != "denied" &&
		h.FullScreenIntent != "denied" &&
		h.PrivateDNS == "off" &&
		(h.UsageAccess == "" || h.UsageAccess == "allowed") &&
		(h.OverlayPermission == "" || h.OverlayPermission == "allowed") {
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
	if IsDevMode(deviceID) {
		if _, err := dbForContext(ctx).Exec(ctx,
			`UPDATE devices SET protection_health = $1, protection_health_reported_at = $2 WHERE id = $3`,
			payload, reportedAt, deviceID,
		); err != nil {
			return protectionHealthChange{}, err
		}
		return protectionHealthChange{}, nil
	}

	var change protectionHealthChange
	if health.Overall == "degraded" {
		alertID := uuid.New()
		err := dbForContext(ctx).QueryRow(ctx,
			`WITH updated_device AS (
			     UPDATE devices
			     SET protection_health = $1, protection_health_reported_at = $2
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
			     SET protection_health = $1, protection_health_reported_at = $2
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
	teacherID, ok := teacherIDForStudent(ctx, studentID)
	if !ok {
		return
	}
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(map[string]interface{}{
		"type": "alert_resolved",
		"data": map[string]interface{}{
			"id":          alertID.String(),
			"device_id":   deviceID.String(),
			"type":        protectionAlertType,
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
