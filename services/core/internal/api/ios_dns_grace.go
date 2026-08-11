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

// effectiveDNSGracePeriod keeps the configured per-device value authoritative
// while preserving the existing global fallback for callers without an
// explicit grace override.
func effectiveDNSGracePeriod(ctx context.Context, deviceID uuid.UUID, requested *int) int {
	if requested != nil && *requested > 0 {
		return *requested
	}
	var configured int
	if err := dbForContext(ctx).QueryRow(ctx,
		"SELECT grace_period_mins FROM devices WHERE id = $1", deviceID,
	).Scan(&configured); err == nil && configured > 0 {
		return configured
	}
	return maxGracePeriod(0)
}

// loadRecentDNSActivity is the shared freshness definition used by scoring
// and teacher-facing iOS status. It returns the latest historical observation
// separately from whether that observation is inside the effective grace.
func loadRecentDNSActivity(ctx context.Context, deviceID uuid.UUID, graceMins int) (dnsActivityInfo, error) {
	var activity dnsActivityInfo
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT MAX(queried_at), COALESCE(
			MAX(queried_at) > now() - INTERVAL '1 minute' * $2,
			false
		) FROM dns_logs WHERE device_id = $1`,
		deviceID, maxGracePeriod(graceMins),
	).Scan(&activity.lastActivity, &activity.fresh)
	return activity, err
}

func dnsStateForActivity(activity dnsActivityInfo, graceInfo dnsGraceInfo, now time.Time, graceMins int) string {
	if activity.fresh {
		return "healthy"
	}
	if dnsWarmupActive(graceInfo, now, graceMins) {
		return "waiting"
	}
	return "missing"
}

// dnsWarmupActive uses the same readiness boundary for scoring and dashboard
// state. Existing iOS rows are backfilled by the Admin migration; a newly
// authenticated iOS row remains in warm-up until its first TokenUpdate.
func dnsWarmupActive(info dnsGraceInfo, now time.Time, graceMins int) bool {
	grace := time.Duration(maxGracePeriod(graceMins)) * time.Minute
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

func maxGracePeriod(value int) int {
	if value > 0 {
		return value
	}
	return silenceGracePeriod
}
