package api

import (
	"fmt"
	"time"
)

// IncidentType is policy, not presentation. Durations are seconds on the wire.
// Detectors must provide trustworthy evidence; a catalog entry is not a detector.
type IncidentType struct {
	Type            string `json:"type"`
	Audience        string `json:"audience"`
	Component       string `json:"component"`
	Severity        string `json:"severity"`
	WarningAfter    int    `json:"warning_after"`
	AttentionAfter  int    `json:"attention_after"`
	CriticalAfter   int    `json:"critical_after"`
	Stability       int    `json:"stability"`
	RepeatWindow    int    `json:"repeat_window"`
	RepeatThreshold int    `json:"repeat_threshold"`
	Absence         bool   `json:"absence"`
	ScheduleAware   bool   `json:"schedule_aware"`
	Tamper          bool   `json:"tamper"`
	Push            bool   `json:"push"`
	Configurable    bool   `json:"configurable"`
	Wired           bool   `json:"wired"`
}

var incidentCatalog = makeIncidentCatalog()

func makeIncidentCatalog() map[string]IncidentType {
	result := map[string]IncidentType{
		"app_access_request": {Type: "app_access_request", Audience: "teacher", Component: "device", Severity: "warning", AttentionAfter: 0, Stability: 0, Push: true, Wired: true},
	}
	add := func(name, severity string, warning, attention, critical int, absence, tamper, push, wired bool) {
		result[name] = IncidentType{Type: name, Audience: "teacher", Component: "device", Severity: severity,
			WarningAfter: warning, AttentionAfter: attention, CriticalAfter: critical, Stability: 300,
			RepeatWindow: 1800, RepeatThreshold: 4, Absence: absence, Tamper: tamper, Push: push, Configurable: !tamper, Wired: wired}
	}
	add("vpn_offline", "warning", 60, 300, 300, true, false, false, true)
	for _, kind := range []string{"vpn_repeated_interruptions", "vpn_always_on_disabled", "vpn_consent_required"} {
		add(kind, "warning", 0, 0, 0, false, false, false, true)
		policy := result[kind]
		// Repetition is cleared only after Android observes ten healthy minutes;
		// confirmed setup/consent repair is immediately actionable and resolvable.
		policy.Stability = 0
		policy.ScheduleAware = kind == "vpn_repeated_interruptions"
		result[kind] = policy
	}
	add("dns_degraded", "warning", 120, 600, 600, true, false, false, true)
	add("device_offline", "warning", 300, 900, 3600, true, false, false, true)
	add("dns_missing", "warning", 180, 600, 1800, true, false, false, true)
	add("private_dns_interference", "warning", 0, 120, 600, false, false, false, false)
	add("device_admin_revoked", "critical", 0, 0, 0, false, true, true, true)
	add("usage_access_revoked", "critical", 0, 0, 0, false, true, false, true)
	add("vpn_permission_revoked", "critical", 0, 0, 0, false, true, true, false)
	add("notification_access_revoked", "warning", 30, 30, 600, false, false, false, true)
	add("overlay_permission_revoked", "warning", 30, 30, 300, false, false, false, true)
	add("mdm_removed", "critical", 0, 0, 0, false, true, true, true)
	add("device_removed", "info", 0, -1, 0, false, false, false, true)
	add("vidi_disabled", "critical", 0, 0, 0, false, true, true, false)
	add("vidi_uninstalled", "critical", 0, 0, 0, false, true, true, false)
	add("background_blocked", "warning", 0, 600, 600, true, false, false, false)
	add("required_update", "warning", 0, 86400, 259200, false, false, false, false)
	add("companion_outdated", "warning", 0, 86400, 259200, false, false, false, false)
	add("companion_missing", "warning", 0, 900, 0, false, false, false, false)
	add("mdm_unavailable", "warning", 900, 3600, 0, true, false, false, false)
	add("connectivity_unstable", "warning", 0, 3600, 0, true, false, false, false)
	add("trusted_time", "warning", 0, -1, 0, false, false, false, false)
	add("app_blocking_unavailable", "warning", 30, 30, 300, false, false, false, false)
	add("notification_blocking_unavailable", "warning", 30, 30, 600, false, false, false, false)
	add("android_user_switch", "warning", 0, 0, 0, false, false, false, true)
	add(iosComplianceIncident, "warning", 0, 0, 0, false, false, false, true)
	compliance := result[iosComplianceIncident]
	compliance.Stability = 0
	compliance.ScheduleAware = true
	result[iosComplianceIncident] = compliance
	for _, name := range []string{"device_identity_mismatch", "certificate_mismatch", "apns_failure", "mdm_pipeline_failure", "database_degraded", "core_unhealthy", "admin_unhealthy", "recovery_worker_failure", "reconciliation_loop", "policy_inconsistent", "websocket_degraded", "push_degraded", "fcm_delivery_failure", "schema_invariant", "job_backlog", "certificate_expiring", "certificate_expired", "upstream_outage", "enrollment_failure", "dns_backend_outage"} {
		audience := "dev"
		if name == "dns_backend_outage" {
			audience = "both"
		}
		result[name] = IncidentType{Type: name, Audience: audience, Component: "system", Severity: "warning", AttentionAfter: 0, Stability: 300, RepeatWindow: 1800, RepeatThreshold: 4}
	}
	for _, name := range []string{"mdm_pipeline_failure", "fcm_delivery_failure", "dns_backend_outage"} {
		c := result[name]
		c.Wired = true
		result[name] = c
	}
	result[runnerDiskPressure] = IncidentType{Type: runnerDiskPressure, Audience: "dev", Component: "system", Severity: "warning", AttentionAfter: 0, Stability: 0, Wired: true}
	return result
}

type IncidentPreference struct {
	Visible          bool  `json:"visible"`
	WarningAttention *bool `json:"warning_attention,omitempty"`
	GraceSeconds     *int  `json:"grace_seconds,omitempty"`
	AttentionSeconds *int  `json:"attention_seconds,omitempty"`
	RepeatThreshold  *int  `json:"repeat_threshold,omitempty"`
}

func validateIncidentPreference(c IncidentType, p IncidentPreference) error {
	if c.Audience == "dev" || !c.Configurable || c.Severity == "critical" {
		return fmt.Errorf("this incident type cannot be suppressed or configured")
	}
	for _, v := range []*int{p.GraceSeconds, p.AttentionSeconds} {
		if v != nil && (*v < 0 || *v > 86400 || (c.CriticalAfter > 0 && *v > c.CriticalAfter)) {
			return fmt.Errorf("timing exceeds the safety limit")
		}
	}
	if p.RepeatThreshold != nil && (*p.RepeatThreshold < 2 || *p.RepeatThreshold > 20) {
		return fmt.Errorf("repeat threshold must be between 2 and 20")
	}
	return nil
}

// IncidentDecision deliberately separates severity, Attention and push.
func incidentDecision(c IncidentType, elapsed time.Duration, impact, confirmed bool, repetitions int) (string, bool) {
	if c.Audience == "both" && !impact {
		return "info", false
	}
	if c.Audience == "dev" {
		if impact {
			return "critical", true
		}
		return "warning", true
	}
	severity := c.Severity
	if elapsed < time.Duration(c.WarningAfter)*time.Second {
		severity = "info"
	}
	// Conditional enforcement failures escalate only with evidence of a required
	// policy being impaired. Ordinary offline/DNS loss itself establishes impact.
	if c.CriticalAfter > 0 && elapsed >= time.Duration(c.CriticalAfter)*time.Second && impact {
		severity = "critical"
	}
	if c.Tamper && !confirmed {
		return "info", false
	}
	attention := severity == "critical" || (severity == "warning" && c.AttentionAfter >= 0 && elapsed >= time.Duration(c.AttentionAfter)*time.Second)
	if repetitions >= c.RepeatThreshold && (c.Type == "vpn_offline" || c.Type == "dns_degraded") {
		if severity == "info" {
			severity = "warning"
		}
		attention = true
	}
	if (c.Type == "notification_access_revoked" || c.Type == "overlay_permission_revoked") && !impact {
		attention = false
	}
	return severity, attention
}
