package api

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	CapabilityVersion     int                `json:"capability_version"`
	AppVersion            string             `json:"app_version"`
	VersionCode           int                `json:"version_code"`
	BuildID               string             `json:"build_id"`
	APILevel              int                `json:"api_level"`
	ServicePresent        bool               `json:"service_present"`
	TunnelActive          bool               `json:"tunnel_active"`
	MonitoringExpected    bool               `json:"monitoring_expected"`
	Consent               string             `json:"consent"`
	AlwaysOnState         string             `json:"always_on_state"`
	ObservationAvailable  bool               `json:"observation_available"`
	AlwaysOnLastVerified  *bool              `json:"always_on_last_verified"`
	LockdownLastVerified  *bool              `json:"lockdown_last_verified"`
	VerifiedAtMS          *int64             `json:"verified_at_ms"`
	ObservedAtMS          int64              `json:"observed_at_ms"`
	LastEstablishedAtMS   *int64             `json:"last_established_at_ms"`
	LastResult            *string            `json:"last_result"`
	OutageSinceMS         *int64             `json:"outage_since_ms"`
	HealthySinceMS        *int64             `json:"healthy_since_ms"`
	RepeatedInterruptions bool               `json:"repeated_interruptions"`
	PossibleVPNConflict   bool               `json:"possible_vpn_conflict"`
	RetryAtMS             int64              `json:"retry_at_ms"`
	BackgroundRestricted  bool               `json:"background_restricted"`
	Interruptions         []VPNInterruption  `json:"interruptions"`
	History               []VPNRecoveryEvent `json:"history"`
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
		if !oneOf(e.Reason, "durable_wake", "heartbeat", "boot_unlock_or_update", "app_foreground", "teacher_request",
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
	if h.AlwaysOnState != "unsupported" && (!h.ServicePresent || !h.TunnelActive || h.VerifiedAtMS == nil ||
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

// Reuse alerts' unique open-incident and resolution lifecycle. Unknown Always-on observations are a no-op.
func reconcileVPNIncidents(ctx context.Context, deviceID, studentID uuid.UUID, h *VPNRecoveryHealth, now time.Time) error {
	if h == nil || IsDevMode(deviceID) || !h.MonitoringExpected {
		return nil
	}
	states := map[string]int{"vpn_repeated_interruptions": 0, "vpn_always_on_disabled": -1}
	if h.RepeatedInterruptions {
		states["vpn_repeated_interruptions"] = 1
	}
	if h.AlwaysOnState == "disabled" {
		states["vpn_always_on_disabled"] = 1
	}
	if oneOf(h.AlwaysOnState, "enabled", "unsupported") {
		states["vpn_always_on_disabled"] = 0
	}
	for kind, state := range states {
		if state < 0 {
			continue
		}
		var id uuid.UUID
		var err error
		if state == 1 {
			err = dbForContext(ctx).QueryRow(ctx, `INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged)
                VALUES ($1, $2, $3, 4, $4, false)
                ON CONFLICT (device_id, type) WHERE resolved_at IS NULL AND type IN ('vpn_repeated_interruptions', 'vpn_always_on_disabled')
                DO NOTHING RETURNING id`, uuid.New(), deviceID, kind, now).Scan(&id)
		} else {
			err = dbForContext(ctx).QueryRow(ctx, `UPDATE alerts SET resolved_at = $3
                WHERE device_id = $1 AND type = $2 AND resolved_at IS NULL RETURNING id`, deviceID, kind, now).Scan(&id)
		}
		if err == pgx.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		if state == 1 {
			BroadcastAlert(ctx, studentID, id, deviceID, kind, 4, now)
		} else {
			broadcastAlertResolvedType(ctx, studentID, deviceID, id, kind, now)
		}
	}
	return nil
}
