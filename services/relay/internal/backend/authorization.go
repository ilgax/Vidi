package backend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"relay/internal/dataplane"
	"relay/internal/statefile"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// refreshError keeps startup diagnostics useful without exposing credentials,
// query text or row data. A server-side failure reports its SQLSTATE; a
// permission-denied failure also reports PostgreSQL's fixed object message
// (for example "permission denied for table devices"), which is schema metadata.
func refreshError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code != "" {
		if pgErr.Code == "42501" {
			return fmt.Errorf("relay authorization refresh unavailable (sqlstate 42501: %s)", pgErr.Message)
		}
		return fmt.Errorf("relay authorization refresh unavailable (sqlstate %s)", pgErr.Code)
	}
	return errors.New("relay authorization refresh unavailable (connection)")
}

// Runtime enablement is evaluated from authoritative records on EVERY refresh,
// not from stale profile observations or cached mode strings.
func RefreshAuthorization(ctx context.Context, pool *pgxpool.Pool, auth *dataplane.MTLSAuthenticator) error {
	rows, err := pool.Query(ctx, `SELECT i.device_id,i.authorized_generation,i.authorized_identity_id,i.authorized_fingerprint
 FROM ios_relay_identities i JOIN devices d ON d.id=i.device_id AND d.ios_enrollment_generation=i.authorized_generation
 JOIN ios_relay_devices r ON r.device_id=d.id JOIN mdm_inventory m ON m.device_id=d.id
 WHERE d.platform='ios' AND d.removed_at IS NULL AND i.authorized_not_after>now()
 AND CASE WHEN split_part(m.payload->>'OSVersion','.',1) ~ '^[0-9]{2,3}$' THEN split_part(m.payload->>'OSVersion','.',1)::integer>=17 ELSE false END
 AND (r.runtime_override='enabled' OR (r.runtime_override='inherit' AND COALESCE((SELECT value->>'fleet_enabled' FROM system_settings WHERE key='ios_relay'),'false')='true'))
 LIMIT 50001`)
	if err != nil {
		return refreshError(err)
	}
	defer rows.Close()
	entries := []dataplane.Authorization{}
	for rows.Next() {
		var e dataplane.Authorization
		if rows.Scan(&e.Device, &e.Generation, &e.Identity, &e.Fingerprint) != nil {
			return errors.New("relay authorization snapshot invalid")
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return refreshError(err)
	}
	return auth.Replace(entries, time.Now())
}

// RunAuthorization refreshes every 15 seconds and persists each confirmed
// snapshot to state (nil disables persistence) for restarts during outages.
func RunAuthorization(ctx context.Context, pool *pgxpool.Pool, auth *dataplane.MTLSAuthenticator, state *statefile.Dir) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	degraded := false
	for {
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := RefreshAuthorization(attempt, pool, auth)
		cancel()
		if err != nil && !degraded {
			slog.Warn("Relay authorization refresh unavailable", "service", "relay", "event_type", "relay.authorization_degraded")
		}
		if err == nil && degraded {
			slog.Info("Relay authorization restored", "service", "relay", "event_type", "relay.authorization_restored")
		}
		if err == nil {
			entries, at := auth.Snapshot()
			if saveErr := statefile.Save(state, "authorization", entries, at); saveErr != nil {
				slog.Warn("Relay authorization snapshot not saved", "service", "relay", "event_type", "relay.state_save_failed")
			}
		}
		degraded = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
