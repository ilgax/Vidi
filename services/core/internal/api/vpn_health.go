package api

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const vpnObservationTTL = 5 * time.Minute

type VPNInterruption struct {
	AtMS       int64   `json:"at_ms"`
	Reason     string  `json:"reason"`
	Result     *string `json:"result,omitempty"`
	DurationMS *int64  `json:"duration_ms,omitempty"`
}

type VPNRecoveryEvent struct {
	AtMS               int64  `json:"at_ms"`
	Reason             string `json:"reason"`
	ServicePresent     bool   `json:"service_present"`
	TunnelActive       bool   `json:"tunnel_active"`
	MonitoringExpected bool   `json:"monitoring_expected"`
	Consent            string `json:"consent"`
	AlwaysOn           *bool  `json:"always_on"`
	Result             string `json:"result"`
	RetryAfterMS       int64  `json:"retry_after_ms"`
}

// Fixed schema and bounds prevent diagnostics from becoming an arbitrary payload log.
type VPNRecoveryHealth struct {
	CapabilityVersion            int                `json:"capability_version"`
	AppVersion                   string             `json:"app_version"`
	VersionCode                  int                `json:"version_code"`
	BuildID                      string             `json:"build_id"`
	APILevel                     int                `json:"api_level"`
	ServicePresent               bool               `json:"service_present"`
	TunnelActive                 bool               `json:"tunnel_active"`
	MonitoringExpected           bool               `json:"monitoring_expected"`
	Consent                      string             `json:"consent"`
	AlwaysOnState                string             `json:"always_on_state"`
	ObservationAvailable         bool               `json:"observation_available"`
	AlwaysOnLastVerified         *bool              `json:"always_on_last_verified"`
	LockdownLastVerified         *bool              `json:"lockdown_last_verified"`
	VerifiedAtMS                 *int64             `json:"verified_at_ms"`
	ObservedAtMS                 int64              `json:"observed_at_ms"`
	LastEstablishedAtMS          *int64             `json:"last_established_at_ms"`
	LastResult                   *string            `json:"last_result"`
	OutageSinceMS                *int64             `json:"outage_since_ms"`
	HealthySinceMS               *int64             `json:"healthy_since_ms"`
	RepeatedInterruptions        bool               `json:"repeated_interruptions"`
	PossibleVPNConflict          bool               `json:"possible_vpn_conflict"`
	RetryAtMS                    int64              `json:"retry_at_ms"`
	BackgroundRestricted         bool               `json:"background_restricted"`
	RecoveryNotificationsEnabled bool               `json:"recovery_notifications_enabled"`
	Interruptions                []VPNInterruption  `json:"interruptions"`
	History                      []VPNRecoveryEvent `json:"history"`
}

func vpnResultValid(s string) bool {
	return oneOf(s, "already_running", "tunnel_recovery_requested", "service_start_requested", "recovered",
		"succeeded", "consent_required", "background_start_restricted", "monitoring_not_expected", "unenrolled", "failed", "recovering", "received")
}

func (h *VPNRecoveryHealth) normalize() error {
	if h == nil {
		return nil
	}
	if h.CapabilityVersion < 2 || h.CapabilityVersion > 100 || h.VersionCode < 0 ||
		len(h.AppVersion) > 64 || len(h.BuildID) > 64 || h.APILevel < 0 || h.APILevel > 100 ||
		len(h.History) > 32 || len(h.Interruptions) > 32 ||
		!oneOf(h.Consent, "unknown", "granted", "required") ||
		!oneOf(h.AlwaysOnState, "enabled", "disabled", "not_currently_verified", "unsupported") {
		return fmt.Errorf("invalid VPN recovery health")
	}
	if h.LastResult != nil && !vpnResultValid(*h.LastResult) {
		return fmt.Errorf("invalid VPN result")
	}
	for _, e := range h.History {
		if !oneOf(e.Reason, "durable_wake", "heartbeat", "boot_unlock_or_update", "app_foreground", "teacher_request", "teacher_fcm_window",
			"live_recovery", "establishment", "unexpected_tunnel_end", "revoked_or_replaced", "service_lost", "foreground_promotion") ||
			!vpnResultValid(e.Result) || !oneOf(e.Consent, "unknown", "granted", "required") || e.RetryAfterMS < 0 {
			return fmt.Errorf("invalid VPN event")
		}
	}
	for _, e := range h.Interruptions {
		if !oneOf(e.Reason, "revoked_or_replaced", "unexpected_tunnel_end", "service_lost", "consent_missing", "unknown") ||
			(e.Result != nil && !vpnResultValid(*e.Result)) || (e.DurationMS != nil && *e.DurationMS < 0) {
			return fmt.Errorf("invalid VPN interruption")
		}
	}
	// Freshness is relative to the device observation so clock skew cannot invent a disabled observation.
	if h.AlwaysOnState != "unsupported" && (!h.ObservationAvailable || !h.ServicePresent || !h.TunnelActive || h.VerifiedAtMS == nil ||
		h.AlwaysOnLastVerified == nil || h.ObservedAtMS < *h.VerifiedAtMS ||
		h.ObservedAtMS-*h.VerifiedAtMS > vpnObservationTTL.Milliseconds()) {
		h.AlwaysOnState = "not_currently_verified"
	} else if h.AlwaysOnState == "enabled" || h.AlwaysOnState == "disabled" {
		if *h.AlwaysOnLastVerified {
			h.AlwaysOnState = "enabled"
		} else {
			h.AlwaysOnState = "disabled"
		}
	}
	return nil
}

// Preserve the existing overall-health display, but do not page for a brief local reconnect.
func protectionNeedsAttention(h ProtectionHealth) bool {
	if h.VPNRecovery == nil {
		return h.Overall == "degraded"
	}
	v := h.VPNRecovery
	h.VPNRecovery = nil
	if !v.MonitoringExpected || (v.Consent != "required" && v.OutageSinceMS != nil &&
		v.ObservedAtMS >= *v.OutageSinceMS && v.ObservedAtMS-*v.OutageSinceMS < 60_000) {
		h.VPN = "active"
	}
	_ = h.normalize()
	return h.Overall == "degraded"
}

// The device owns the ten-minute stability threshold; the shared incident engine owns
// identity, suppression, Attention, history, delivery and resolution. Unknown is no observation.
func vpnIncidentObservations(deviceID, studentID uuid.UUID, h *VPNRecoveryHealth, now time.Time) []IncidentObservation {
	if h == nil {
		return nil
	}
	if !h.MonitoringExpected {
		var observations []IncidentObservation
		for _, kind := range []string{"vpn_offline", "vpn_repeated_interruptions", "vpn_always_on_disabled", "vpn_consent_required"} {
			observations = append(observations, IncidentObservation{Type: kind, DeviceID: &deviceID,
				StudentID: &studentID, At: now, Healthy: true, ResolutionReason: "monitoring_ended"})
		}
		return observations
	}
	observations := []IncidentObservation{{Type: "vpn_repeated_interruptions", DeviceID: &deviceID,
		StudentID: &studentID, At: now, Healthy: !h.RepeatedInterruptions, Impacted: h.RepeatedInterruptions}}
	if oneOf(h.AlwaysOnState, "enabled", "disabled", "unsupported") {
		observations = append(observations, IncidentObservation{Type: "vpn_always_on_disabled", DeviceID: &deviceID,
			StudentID: &studentID, At: now, Healthy: h.AlwaysOnState != "disabled"})
	}
	if oneOf(h.Consent, "granted", "required") {
		observations = append(observations, IncidentObservation{Type: "vpn_consent_required", DeviceID: &deviceID,
			StudentID: &studentID, At: now, Healthy: h.Consent == "granted", Impacted: h.Consent == "required"})
	}
	return observations
}

func reconcileVPNIncidents(ctx context.Context, deviceID, studentID uuid.UUID, h *VPNRecoveryHealth, now time.Time) error {
	for _, observation := range vpnIncidentObservations(deviceID, studentID, h, now) {
		observation.Details = map[string]any{"vpn_recovery": h}
		if _, err := ObserveIncident(ctx, observation); err != nil {
			return err
		}
	}
	return reconcileVPNIncidentRoots(ctx, deviceID)
}

// Keep the outage timeline, but root its generic symptom under the actionable
// cause. Recompute from open conditions so an ordinary outage reappears when
// its specific cause clears. Always-on setup is a separate configuration issue.
func reconcileVPNIncidentRoots(ctx context.Context, deviceID uuid.UUID) error {
	rows, err := dbForContext(ctx).Query(ctx, `WITH causes AS (
        SELECT
          (SELECT id FROM incidents WHERE device_id=$1 AND type='vpn_consent_required' AND resolved_at IS NULL AND healthy_since IS NULL LIMIT 1) AS consent,
          (SELECT id FROM incidents WHERE device_id=$1 AND type='vpn_repeated_interruptions' AND resolved_at IS NULL AND healthy_since IS NULL LIMIT 1) AS repeated,
          (SELECT id FROM incidents WHERE device_id=$1 AND type='device_offline' AND resolved_at IS NULL AND healthy_since IS NULL LIMIT 1) AS offline,
          EXISTS(SELECT 1 FROM incidents WHERE device_id=$1 AND type='vpn_offline' AND resolved_at IS NULL AND healthy_since IS NULL) AS vpn_down
    ), roots AS (
        SELECT i.id, CASE WHEN i.type='vpn_offline' THEN COALESCE(c.consent,c.repeated,c.offline)
                         WHEN c.vpn_down THEN c.consent ELSE NULL END AS root_id
        FROM incidents i CROSS JOIN causes c
        WHERE i.device_id=$1 AND i.resolved_at IS NULL AND i.type IN ('vpn_offline','vpn_repeated_interruptions')
    ) UPDATE incidents i SET root_id=r.root_id,version=i.version+1 FROM roots r
      WHERE i.id=r.id AND i.root_id IS DISTINCT FROM r.root_id RETURNING i.id`, deviceID)
	if err != nil {
		return err
	}
	var changed []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		changed = append(changed, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range changed {
		broadcastIncident(ctx, id)
	}
	return nil
}

func vpnMonitoringIncident(kind string) bool {
	return oneOf(kind, "vpn_offline", "vpn_repeated_interruptions", "vpn_always_on_disabled", "vpn_consent_required")
}

func vpnMonitoringExpected(h ProtectionHealth) bool {
	return h.VPNRecovery == nil || h.VPNRecovery.MonitoringExpected
}
