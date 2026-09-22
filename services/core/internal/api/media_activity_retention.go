package api

import (
	"context"
	"time"
)

// CleanupMediaActivities enforces the existing 30-day activity lifecycle at
// interval level. Expired intervals are removed, their parent activity is
// recomputed from the remaining intervals, and parents without intervals are
// deleted so an old interval can never survive on a newer logical activity.
func CleanupMediaActivities(ctx context.Context, now time.Time) error {
	cutoff := now.UTC().Add(-mediaActivityRetention)
	return withDBTransaction(ctx, func(executor sqlExecutor) error {
		// Reference changes and asset uploads lock the same device rows.
		// Acquire these before deleting so a concurrent enrichment cannot add
		// a reference behind the orphan DELETE's statement snapshot.
		if _, err := executor.Exec(ctx, `SELECT id FROM devices
            WHERE id IN (SELECT device_id FROM media_activities
                         UNION SELECT device_id FROM media_activity_assets)
            ORDER BY id FOR UPDATE`); err != nil {
			return err
		}
		_, err := executor.Exec(ctx,
			`WITH expired AS (
			     DELETE FROM media_activity_intervals
			     WHERE ended_at < $1
			     RETURNING media_activity_id
			 ),
			 affected AS (
			     SELECT media_activity_id FROM expired
			     UNION
			     SELECT a.id FROM media_activities a
			     WHERE NOT EXISTS (
			         SELECT 1 FROM media_activity_intervals i
			         WHERE i.media_activity_id = a.id
			     )
			 ),
			 recomputed AS (
			     UPDATE media_activities a
			     SET first_started_at = s.first_started_at,
			         last_ended_at = s.last_ended_at,
			         observed_playing_ms = s.observed_playing_ms,
			         updated_at = now()
			     FROM (
			         SELECT i.media_activity_id,
			                MIN(i.started_at) AS first_started_at,
			                MAX(i.ended_at) AS last_ended_at,
			                COALESCE(SUM(i.played_ms), 0) AS observed_playing_ms
			         FROM media_activity_intervals i
			         WHERE i.ended_at >= $1
			           AND i.media_activity_id IN (SELECT media_activity_id FROM affected)
			         GROUP BY i.media_activity_id
			     ) s
			     WHERE a.id = s.media_activity_id
			     RETURNING a.id
			 )
			 DELETE FROM media_activities a
			 WHERE a.id IN (SELECT media_activity_id FROM affected)
			   AND NOT EXISTS (
			       SELECT 1 FROM media_activity_intervals i
			       WHERE i.media_activity_id = a.id AND i.ended_at >= $1
			   )`,
			cutoff,
		)
		if err != nil {
			return err
		}
		_, err = executor.Exec(ctx, `DELETE FROM media_activity_assets asset
            WHERE NOT EXISTS (SELECT 1 FROM media_activities a
                WHERE a.device_id = asset.device_id
                  AND (a.artwork_sha256 = asset.sha256 OR a.app_icon_sha256 = asset.sha256))`)
		return err
	})
}
