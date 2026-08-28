package api

import (
	"context"
	"time"

	"core/internal/db"
)

const browsingActivityRetention = 30 * 24 * time.Hour

// CleanupBrowsingActivities enforces the same 30-day lifecycle used by raw DNS
// diagnostics. It runs from Core's existing hourly maintenance loop, keeping
// retention work out of the DNS request and browsing-upsert hot paths.
func CleanupBrowsingActivities(ctx context.Context, now time.Time) error {
	cutoff := now.UTC().Add(-browsingActivityRetention)
	_, err := db.Pool.Exec(
		ctx,
		"DELETE FROM browsing_activities WHERE started_at < $1",
		cutoff,
	)
	return err
}
