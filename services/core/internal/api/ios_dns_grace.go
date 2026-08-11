package api

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type dnsGraceInfo struct {
	platform          string
	managementReadyAt *time.Time
	enrolledAt        time.Time
}

type dnsActivityInfo struct {
	lastActivity *time.Time
	fresh        bool
}

func loadDNSGraceInfo(ctx context.Context, deviceID uuid.UUID) (dnsGraceInfo, error) {
	var info dnsGraceInfo
	err := dbForContext(ctx).QueryRow(ctx,
		"SELECT platform, management_ready_at, enrolled_at FROM devices WHERE id = $1", deviceID,
	).Scan(&info.platform, &info.managementReadyAt, &info.enrolledAt)
	return info, err
}

// loadRecentDNSActivity is the shared freshness definition used by scoring
// and teacher-facing iOS status. DNS activity is tracked by last_dns_at,
// which every accepted DNS query refreshes independently of management
// contact. The DNS-silence threshold is a fixed 2h window, never the legacy
// per-device grace_period_mins.
func loadRecentDNSActivity(ctx context.Context, deviceID uuid.UUID) (dnsActivityInfo, error) {
	var activity dnsActivityInfo
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT last_dns_at, COALESCE(
			last_dns_at > now() - $2::interval,
			false
		) FROM devices WHERE id = $1`,
		deviceID, dnsSilenceDuration,
	).Scan(&activity.lastActivity, &activity.fresh)
	return activity, err
}

func dnsStateForActivity(activity dnsActivityInfo, graceInfo dnsGraceInfo, now time.Time) string {
	if activity.fresh {
		return "healthy"
	}
	if dnsWarmupActive(graceInfo, now) {
		return "waiting"
	}
	return "missing"
}

// dnsWarmupActive uses the same readiness boundary for scoring and dashboard
// state. Existing iOS rows are backfilled by the Admin migration; a newly
// authenticated iOS row remains in warm-up until its first TokenUpdate. The
// warm-up window is the DNS-silence threshold — a brand-new enrollment is
// given the same 2h window before DNS silence is asserted.
func dnsWarmupActive(info dnsGraceInfo, now time.Time) bool {
	grace := dnsSilenceDuration
	if info.platform == "ios" {
		if info.managementReadyAt == nil {
			return true
		}
		return now.Before(info.managementReadyAt.Add(grace))
	}
	if info.enrolledAt.IsZero() {
		return false
	}
	return now.Before(info.enrolledAt.Add(grace))
}
