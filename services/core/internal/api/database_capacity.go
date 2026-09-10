package api

import (
	"context"
	"log/slog"
	"time"
)

type databaseCapacity struct {
	used, usable, idleTransactions int
}

func readDatabaseCapacity(ctx context.Context) (databaseCapacity, error) {
	var capacity databaseCapacity
	err := dbForContext(ctx).QueryRow(ctx, `SELECT
 count(*) FILTER (WHERE backend_type='client backend'),
 current_setting('max_connections')::int
   - current_setting('superuser_reserved_connections')::int
   - COALESCE(current_setting('reserved_connections',true),'0')::int,
 count(*) FILTER (WHERE state IN ('idle in transaction','idle in transaction (aborted)')
                  AND state_change < now()-interval '1 minute')
 FROM pg_stat_activity`).Scan(&capacity.used, &capacity.usable, &capacity.idleTransactions)
	return capacity, err
}

func (c databaseCapacity) observation() IncidentObservation {
	return IncidentObservation{
		Type: "database_degraded", Component: "postgres", Key: "connection_capacity",
		Healthy: c.usable > 0 && c.used*100 < c.usable*80 && c.idleTransactions == 0,
		// Capacity pressure is actionable evidence, but does not prove user impact.
		Details: map[string]any{"used_connections": c.used, "usable_connections": c.usable,
			"idle_transactions_over_60s": c.idleTransactions},
	}
}

// StartDatabaseCapacityMonitor is independent of device reconciliation so a long
// device sweep cannot hide connection pressure. It reuses Core's bounded pool.
func StartDatabaseCapacityMonitor(ctx context.Context) {
	SafeGo(func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		unknown := true
		for {
			runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			capacity, err := readDatabaseCapacity(runCtx)
			if err == nil {
				observation := capacity.observation()
				if !observation.Healthy {
					slog.Warn("database connection pressure", "used", capacity.used,
						"usable", capacity.usable, "idle_transactions", capacity.idleTransactions)
				}
				if unknown {
					// A missed sample or process restart breaks continuous recovery.
					unavailable := observation
					unavailable.Unavailable = true
					unavailable.Healthy = false
					_, err = ObserveIncident(runCtx, unavailable)
				}
				if err == nil {
					_, err = ObserveIncident(runCtx, observation)
				}
			}
			unknown = err != nil
			if err != nil && ctx.Err() == nil {
				// This signal does not require a database write. External health/log
				// monitoring is still needed when the database cannot store incidents.
				slog.Error("database capacity monitor failed", "err", err)
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}
