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
//	dns_status:        active | silent | unknown  (last_dns_at)
//
// devices.status continues to carry the risk signal (silent /
// vpn_suspected) and the explicit removal state (removed). Timeouts never
// write 'removed'; only explicit removal flows do.

const (
	managementStatusOnline  = "online"
	managementStatusOffline = "offline"
	dnsStatusActive         = "active"
	dnsStatusSilent         = "silent"
	dnsStatusUnknown        = "unknown"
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

// dnsStatus derives active/silent from the last accepted DNS query. A device
// that has never produced a DNS log is reported as unknown.
func dnsStatus(now time.Time, lastDNS *time.Time) string {
	if lastDNS == nil {
		return dnsStatusUnknown
	}
	if now.Sub(*lastDNS) < dnsSilenceDuration {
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
