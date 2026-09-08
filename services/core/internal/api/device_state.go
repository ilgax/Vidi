package api

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── Independent device signals ────────────────────────────────────────────────
//
// management_status and dns_status are derived from two independent
// timestamps and are never stored side by side in the legacy mutually
// exclusive devices.status column:
//
//	management_status: online | offline        (last_management_checkin)
//	dns_status:        active | silent | degraded | unknown
//
// Enrollment removal is represented by devices.removed_at. DNS silence and
// VPN suspicion are represented by derived state and alerts; they never use
// devices.status. The legacy column remains physically present only for
// rollback compatibility and is not a production source of truth.

const (
	managementStatusOnline  = "online"
	managementStatusOffline = "offline"
	dnsStatusActive         = "active"
	dnsStatusSilent         = "silent"
	dnsStatusUnknown        = "unknown"
	dnsStatusDegraded       = "degraded"
)

// managementStatus derives online/offline from the single canonical offline
// calculation (ManagementOffline) so the teacher API and the monitor always
// agree for the same database row and time.
func managementStatus(now time.Time, lastManagement *time.Time, enrolledAt time.Time) string {
	if ManagementOffline(now, lastManagement, enrolledAt) {
		return managementStatusOffline
	}
	return managementStatusOnline
}

// ManagementOffline is the ONE canonical management-offline calculation.
//
// Semantics:
//
//	reference time =
//	    last_management_checkin if non-null
//	    otherwise enrolled_at
//	offline = now - reference >= DEVICE_OFFLINE_HOURS (default 48h)
//
// A device that has genuinely never recorded either timestamp (zero values)
// is treated as ONLINE: a just-created row must never receive a bogus
// offline alert, and the enrollment warm-up stays conservative until there
// is actual evidence of age. DNS activity never influences this signal.
//
// Teacher serialization and monitor alert creation both call this function,
// so they cannot drift.
func ManagementOffline(now time.Time, lastManagement *time.Time, enrolledAt time.Time) bool {
	reference := enrolledAt
	if lastManagement != nil {
		reference = *lastManagement
	}
	if reference.IsZero() {
		return false
	}
	return now.Sub(reference) >= deviceOfflineDuration
}

// dnsStatus derives the teacher-facing DNS dimension.
//
// An Android client explicitly reporting emergency DNS fallback
// (dns_protection = "degraded") takes precedence over silence: the client
// is resolving through its underlying network, so "no Vidi logs" must not
// be shown as "DNS silent". Absent that signal the status derives from the
// last accepted DNS query (active/silent) and a device that never produced
// a DNS log is unknown.
//
// dnsMonitoringResumedAt is the server-side recovery grace: it is set only
// when persisted protection health transitions degraded -> monitored. DNS
// silence additionally requires the grace window to have expired, so an
// async DNS-logging race after recovery can never be misread as silence.
func dnsStatus(now time.Time, lastDNS *time.Time, protection *ProtectionHealth, resumedAt *time.Time) string {
	if protection != nil && protection.DNSProtection == dnsProtectionDegraded {
		return dnsStatusDegraded
	}
	if lastDNS == nil {
		return dnsStatusUnknown
	}
	if now.Sub(*lastDNS) < dnsSilenceDuration {
		return dnsStatusActive
	}
	// No recent Vidi DNS activity: silence applies, but only after the
	// deterministic recovery grace has expired. The grace is set on the
	// degraded -> monitored transition, so a recovery heartbeat that lands
	// before async DNS logs persist never triggers a false silent alert.
	if resumedAt != nil && now.Before(resumedAt.Add(dnsSilenceDuration)) {
		return dnsStatusActive
	}
	return dnsStatusSilent
}

// ── Offline alert lifecycle ───────────────────────────────────────────────────
//
// A device becomes management-offline after DEVICE_OFFLINE_THRESHOLD without
// control contact. The transition inserts a single unresolved 'offline'
// alert (idempotent per device via insertAlertSQL), and every successful
// management contact resolves it immediately. DNS activity neither creates
// nor resolves offline state.

// EnsureOfflineAlert fires (idempotently) the offline alert for a device
// that has lost management contact. Callers must have already evaluated
// ManagementOffline. Returns nothing; failures are logged.
func EnsureOfflineAlert(ctx context.Context, deviceID uuid.UUID, studentID uuid.UUID) {
	if incidentsActive.Load() {
		return
	} // The v2 worker uses per-type timings.
	alertID := uuid.New()
	now := time.Now()

	err := dbForContext(ctx).QueryRow(ctx,
		insertAlertSQL,
		alertID, deviceID, "offline", 2, now,
	).Scan(&alertID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("offline: alert insert failed", "device_id", deviceID, "err", err)
		}
		return
	}
	BroadcastAlert(ctx, studentID, alertID, deviceID, "offline", 2, now)
}

// ResolveOfflineAlert resolves an unresolved offline alert as soon as a
// real management contact arrives. Safe to call on every authenticated
// heartbeat/Connect/monitor pass; the UPDATE is a no-op on a device without
// an offline alert. Idempotent.
func ResolveOfflineAlert(ctx context.Context, deviceID, studentID uuid.UUID) {
	if incidentsActive.Load() {
		observeDeviceCondition(ctx, deviceID, studentID, "device_offline", true, false, false)
		return
	}
	var alertID uuid.UUID
	now := time.Now()
	err := dbForContext(ctx).QueryRow(ctx,
		`UPDATE alerts SET resolved_at = $2
		 WHERE device_id = $1 AND type = 'offline' AND resolved_at IS NULL
		 RETURNING id`, deviceID, now,
	).Scan(&alertID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("offline: resolve alert failed", "device_id", deviceID, "err", err)
		}
		return
	}
	broadcastAlertResolved(ctx, studentID, deviceID, alertID, now)
}
