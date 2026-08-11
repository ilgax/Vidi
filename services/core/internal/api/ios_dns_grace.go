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

func loadDNSGraceInfo(ctx context.Context, deviceID uuid.UUID) (dnsGraceInfo, error) {
	var info dnsGraceInfo
	err := dbForContext(ctx).QueryRow(ctx,
		"SELECT platform, management_ready_at, enrolled_at FROM devices WHERE id = $1", deviceID,
	).Scan(&info.platform, &info.managementReadyAt, &info.enrolledAt)
	return info, err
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
