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

// managementStatus derives online/offline from the management contact
// timestamp. A device that has never contacted the control plane is treated
// as online during the enrollment warm-up window and offline afterwards.
func managementStatus(now time.Time, lastManagement *time.Time, enrolledAt time.Time) string {
	if managementOffline(now, lastManagement, enrolledAt) {
		return managementStatusOffline
	}
	return managementStatusOnline
}

// managementOffline reports whether the device failed to maintain management
// contact for DEVICE_OFFLINE_THRESHOLD. A nil lastManagement falls back to
// the enrollment timestamp for a sane warm-up boundary.
func managementOffline(now time.Time, lastManagement *time.Time, enrolledAt time.Time) bool {
	reference := enrolledAt
	if lastManagement != nil {
		reference = *lastManagement
	}
	if reference.IsZero() {
		return false
	}
	return now.Sub(reference) >= deviceOfflineDuration
}

// IsManagementOffline reports whether the most recent management contact is
// older than DEVICE_OFFLINE_THRESHOLD. A device that has never contacted the
// control plane is offline. Exposed for the monitor sweep and tests.
func IsManagementOffline(now time.Time, lastManagement *time.Time) bool {
	if lastManagement == nil {
		return true
	}
	return now.Sub(*lastManagement) >= deviceOfflineDuration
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

// dnsSilentNow reports whether the last accepted DNS query is older than the
// DNS silence threshold. Callers must additionally respect monitored hours.
func dnsSilentNow(now time.Time, lastDNS *time.Time) bool {
	if lastDNS == nil {
		return true
	}
	return now.Sub(*lastDNS) >= dnsSilenceDuration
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
// IsManagementOffline. Returns nothing; failures are logged.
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
