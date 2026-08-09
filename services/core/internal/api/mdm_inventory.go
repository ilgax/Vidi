package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── iOS inventory + installed-app persistence ─────────────────────────────────
//
// DeviceInformation is requested only when explicitly needed (after initial
// enrollment, on teacher request, or when a repair workflow needs fresh
// state). InstalledApplicationList is strictly on demand. The latest result
// per device is kept with its capture timestamp; nothing here polls.

// inventoryStaleness is the age beyond which cached DeviceInformation is
// considered stale for repair/check flows.
const inventoryStaleness = 24 * time.Hour

// persistDeviceInventory stores the latest DeviceInformation QueryResponses
// map as JSONB keyed by device.
func persistDeviceInventory(ctx context.Context, deviceID uuid.UUID, responses map[string]any) error {
	payload, err := json.Marshal(responses)
	if err != nil {
		return fmt.Errorf("marshal device inventory: %w", err)
	}
	_, err = dbForContext(ctx).Exec(ctx,
		`INSERT INTO mdm_inventory (device_id, payload, captured_at)
		 VALUES ($1, $2, now())
		 ON CONFLICT (device_id) DO UPDATE
		 SET payload = EXCLUDED.payload, captured_at = now()`,
		deviceID, payload,
	)
	if err != nil {
		return fmt.Errorf("persist device inventory: %w", err)
	}
	return nil
}

// replaceInstalledApps atomically replaces the stored app inventory for the
// device with the newest report. Each row carries the inventory timestamp.
func replaceInstalledApps(ctx context.Context, deviceID uuid.UUID, apps []reportedApp) error {
	now := time.Now().UTC()
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx, `DELETE FROM mdm_installed_apps WHERE device_id = $1`, deviceID); err != nil {
			return fmt.Errorf("clear installed apps: %w", err)
		}
		for _, app := range apps {
			if app.Identifier == "" || app.Name == "" {
				continue
			}
			if _, err := exec.Exec(ctx,
				`INSERT INTO mdm_installed_apps (device_id, bundle_id, name, version, captured_at)
				 VALUES ($1, $2, $3, $4, $5)
				 ON CONFLICT (device_id, bundle_id) DO UPDATE
				 SET name = EXCLUDED.name, version = EXCLUDED.version, captured_at = EXCLUDED.captured_at`,
				deviceID, app.Identifier, app.Name, appVersionLabel(app), now,
			); err != nil {
				return fmt.Errorf("upsert installed app: %w", err)
			}
		}
		return nil
	})
}

// appVersionLabel prefers the marketing ShortVersion with the build Version
// as a fallback, matching how the dashboard displays "1.2.3 (build)".
func appVersionLabel(app reportedApp) string {
	if app.ShortVersion != "" {
		return app.ShortVersion
	}
	return app.Version
}

// loadInventoryFields reads the persisted inventory as a typed map so repair
// and teacher flows do not decode JSON twice.
func loadInventoryFields(ctx context.Context, deviceID uuid.UUID) (map[string]any, *time.Time, error) {
	var payload []byte
	var capturedAt time.Time
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT payload, captured_at FROM mdm_inventory WHERE device_id = $1`, deviceID,
	).Scan(&payload, &capturedAt)
	if err != nil {
		return nil, nil, err
	}
	fields := make(map[string]any)
	if err := json.Unmarshal(payload, &fields); err != nil {
		return nil, nil, fmt.Errorf("decode inventory payload: %w", err)
	}
	return fields, &capturedAt, nil
}

// inventoryIsStale reports whether the latest inventory is older than the
// staleness window or absent.
func inventoryIsStale(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var capturedAt *time.Time
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT captured_at FROM mdm_inventory WHERE device_id = $1`, deviceID,
	).Scan(&capturedAt); err != nil {
		if err == pgx.ErrNoRows {
			return true, nil
		}
		return false, err
	}
	if capturedAt == nil {
		return true, nil
	}
	return time.Since(*capturedAt) > inventoryStaleness, nil
}

// lastInventoryTime returns the capture timestamp (or nil) plus the joined
// device row for teacher status views.
func lastInventoryTime(ctx context.Context, deviceID uuid.UUID) (*time.Time, error) {
	var capturedAt *time.Time
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT captured_at FROM mdm_inventory WHERE device_id = $1`, deviceID,
	).Scan(&capturedAt)
	if err != nil {
		return nil, err
	}
	return capturedAt, nil
}
