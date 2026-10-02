package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── iOS inventory + installed-app persistence ─────────────────────────────────
//
// DeviceInformation is requested only when explicitly needed (after initial
// enrollment, on teacher request, or when a repair workflow needs fresh
// state). Full InstalledApplicationList is on demand; automated filtered
// compliance has separate storage and processing. The latest full result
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
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx,
			`INSERT INTO mdm_inventory (device_id, payload, captured_at)
			 VALUES ($1, $2, now())
			 ON CONFLICT (device_id) DO UPDATE
			 SET payload = EXCLUDED.payload, captured_at = now()`,
			deviceID, payload,
		); err != nil {
			return fmt.Errorf("persist device inventory: %w", err)
		}
		return updateCanonicalIOSFieldsWithExecutor(ctx, exec, deviceID, responses)
	})
}

type canonicalIOSFields struct {
	Name      string
	OSVersion string
	Model     string
}

func canonicalIOSInventoryFields(fields map[string]any) canonicalIOSFields {
	return canonicalIOSFields{
		Name:      usefulIOSDeviceName(stringField(fields, "DeviceName")),
		OSVersion: stringField(fields, "OSVersion"),
		Model: resolveIOSModel(
			stringField(fields, "ProductName"),
			stringField(fields, "ModelName"),
			stringField(fields, "Model"),
		),
	}
}

func stringField(fields map[string]any, key string) string {
	value, ok := fields[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(value)
}

func usefulIOSDeviceName(value string) string {
	value = strings.TrimSpace(value)
	switch strings.ToLower(value) {
	case "", "iphone", "ipad", "ipod", "ipod touch":
		return ""
	default:
		return value
	}
}

func parseMDMRawPayload(raw string) (map[string]any, error) {
	encoded := strings.TrimSpace(raw)
	if encoded == "" {
		return nil, fmt.Errorf("empty raw payload")
	}
	rawPlist, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		// Accept a raw XML fixture as well as NanoMDM's v0.9.0 Base64 field.
		rawPlist = []byte(encoded)
	}
	fields := make(map[string]any)
	if err := plistUnmarshal(rawPlist, &fields); err != nil {
		return nil, fmt.Errorf("decode raw MDM plist: %w", err)
	}
	return fields, nil
}

func updateCanonicalIOSFields(ctx context.Context, deviceID uuid.UUID, fields map[string]any) error {
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		return updateCanonicalIOSFieldsWithExecutor(ctx, exec, deviceID, fields)
	})
}

func updateCanonicalIOSFieldsWithExecutor(ctx context.Context, exec sqlExecutor, deviceID uuid.UUID, fields map[string]any) error {
	canonical := canonicalIOSInventoryFields(fields)
	if canonical.Name == "" && canonical.OSVersion == "" && canonical.Model == "" {
		return nil
	}
	if _, err := exec.Exec(ctx,
		`UPDATE devices
		 SET name = CASE WHEN NULLIF($2, '') IS NULL THEN name ELSE $2 END,
		     os_version = CASE WHEN NULLIF($3, '') IS NULL THEN os_version ELSE $3 END,
		     model = CASE WHEN NULLIF($4, '') IS NULL THEN model ELSE $4 END
		 WHERE id = $1`,
		deviceID, canonical.Name, canonical.OSVersion, canonical.Model,
	); err != nil {
		return fmt.Errorf("update canonical iOS device fields: %w", err)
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
		if _, err := exec.Exec(ctx,
			`INSERT INTO mdm_installed_app_inventory (device_id, captured_at)
			 VALUES ($1, $2)
			 ON CONFLICT (device_id) DO UPDATE SET captured_at = EXCLUDED.captured_at`,
			deviceID, now,
		); err != nil {
			return fmt.Errorf("record installed app inventory timestamp: %w", err)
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
		return recordAppSnapshot(ctx, exec, deviceID, iosAppSnapshot(apps), now)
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
