package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// These alerts describe a live operational condition. Once management has
// explicitly removed a device, those conditions are no longer actionable. The
// removal alert is kept separately as the terminal enrollment-state signal.
const removedDeviceDerivedAlertTypes = "'silent', 'protection_degraded', 'offline', 'vpn_suspected', 'android_user_switch'"

type removalAlertChange struct {
	id    uuid.UUID
	type_ string
}

var (
	errDevicePurgeNotFound   = errors.New("device not found")
	errDevicePurgeNotRemoved = errors.New("device is not removed")
)

// markDeviceRemoved is the single Core state transition for explicit device
// removal. It is deliberately not used by timeout/inactivity monitors: those
// paths may create operational alerts, but can never infer enrollment removal.
//
// The enrollment and alert changes share a transaction when the configured DB is a
// pgx pool. The direct-execution fallback exists for the lightweight DB doubles
// used by the unit tests and preserves the same SQL ordering.
func markDeviceRemoved(ctx context.Context, deviceID, studentID uuid.UUID, source string) error {
	if incidentsActive.Load() {
		return markDeviceRemovedV2(ctx, deviceID, studentID, source)
	}
	now := time.Now().UTC()
	var resolved []removalAlertChange
	var createdRemoved *uuid.UUID

	err := withDBTransaction(ctx, func(exec sqlExecutor) error {
		// removed_at is canonical. The legacy status mirror is retained only so
		// a rollback to the previous binary still sees a terminal device row;
		// no current code reads it for enrollment, health, or risk semantics.
		tag, err := exec.Exec(ctx,
			"UPDATE devices SET removed_at = COALESCE(removed_at, $2), status = 'removed' WHERE id = $1",
			deviceID, now,
		)
		if err != nil {
			return fmt.Errorf("update removed device status: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("update removed device status: device disappeared")
		}

		rows, err := exec.Query(ctx,
			`UPDATE alerts
			 SET resolved_at = $2
			 WHERE device_id = $1
			   AND resolved_at IS NULL
			   AND type IN (`+removedDeviceDerivedAlertTypes+`)
			 RETURNING id, type`,
			deviceID, now,
		)
		if err != nil {
			return fmt.Errorf("resolve removed-device operational alerts: %w", err)
		}
		for rows.Next() {
			var change removalAlertChange
			if err := rows.Scan(&change.id, &change.type_); err != nil {
				rows.Close()
				return fmt.Errorf("scan removed-device alert resolution: %w", err)
			}
			resolved = append(resolved, change)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("read removed-device alert resolutions: %w", err)
		}
		rows.Close()

		alertID := uuid.New()
		err = exec.QueryRow(ctx,
			`WITH device_lock AS (
			   SELECT pg_advisory_xact_lock(hashtextextended($1::uuid::text, 0))
			)
			 INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged)
			 SELECT $2, $1, 'removed', 4, $3, false
			 FROM device_lock
			 WHERE NOT EXISTS (
			   SELECT 1 FROM alerts
			   WHERE device_id = $1 AND type = 'removed' AND resolved_at IS NULL
			 )
			 RETURNING id`,
			deviceID, alertID, now,
		).Scan(&alertID)
		switch {
		case err == nil:
			createdRemoved = &alertID
		case errors.Is(err, pgx.ErrNoRows):
			// An existing unresolved removal alert is the canonical one.
		default:
			return fmt.Errorf("ensure removed alert: %w", err)
		}

		// If old data contains duplicate unresolved removal alerts, retain the
		// oldest one and resolve the rest. This is bounded runtime convergence,
		// not a global destructive cleanup migration.
		rows, err = exec.Query(ctx,
			`WITH canonical AS (
			   SELECT id FROM alerts
			   WHERE device_id = $1 AND type = 'removed' AND resolved_at IS NULL
			   ORDER BY triggered_at ASC, id ASC
			   LIMIT 1
			 )
			 UPDATE alerts
			 SET resolved_at = $2
			 WHERE device_id = $1
			   AND type = 'removed'
			   AND resolved_at IS NULL
			   AND id NOT IN (SELECT id FROM canonical)
			 RETURNING id, type`,
			deviceID, now,
		)
		if err != nil {
			return fmt.Errorf("converge removed alerts: %w", err)
		}
		for rows.Next() {
			var change removalAlertChange
			if err := rows.Scan(&change.id, &change.type_); err != nil {
				rows.Close()
				return fmt.Errorf("scan duplicate removed alert: %w", err)
			}
			resolved = append(resolved, change)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("read duplicate removed alerts: %w", err)
		}
		rows.Close()
		return nil
	})
	if err != nil {
		slog.Error("mark device removed failed", "device_id", deviceID, "source", source, "err", err)
		return err
	}
	deviceToStudentCache.Delete(deviceID)
	SetDevMode(deviceID, false)

	for _, change := range resolved {
		broadcastAlertResolvedType(ctx, studentID, deviceID, change.id, change.type_, now)
	}
	if createdRemoved != nil {
		BroadcastAlert(ctx, studentID, *createdRemoved, deviceID, "removed", 4, now)
	}
	return nil
}

// purgeRemovedDevice permanently deletes a device only after locking and
// checking its terminal removed state. All device-owned tables use the schema's
// ON DELETE CASCADE relationships; enrollment tokens intentionally retain their
// token/history row while losing the device reference, matching the old hard
// delete compatibility behavior without leaving an FK reference to a deleted
// device.
func purgeRemovedDevice(ctx context.Context, deviceID uuid.UUID) error {
	err := withDBTransaction(ctx, func(exec sqlExecutor) error {
		var removedAt *time.Time
		if err := exec.QueryRow(ctx,
			"SELECT removed_at FROM devices WHERE id = $1 FOR UPDATE", deviceID,
		).Scan(&removedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errDevicePurgeNotFound
			}
			return fmt.Errorf("lock device for purge: %w", err)
		}
		if removedAt == nil {
			return errDevicePurgeNotRemoved
		}

		if _, err := exec.Exec(ctx,
			"UPDATE enrollment_tokens SET device_id = NULL WHERE device_id = $1",
			deviceID,
		); err != nil {
			return fmt.Errorf("detach enrollment tokens: %w", err)
		}
		if _, err := exec.Exec(ctx,
			"DELETE FROM dns_log_receipts WHERE device_id = $1",
			deviceID,
		); err != nil {
			return fmt.Errorf("delete DNS log receipts: %w", err)
		}
		tag, err := exec.Exec(ctx,
			"DELETE FROM devices WHERE id = $1 AND removed_at IS NOT NULL",
			deviceID,
		)
		if err != nil {
			return fmt.Errorf("delete removed device: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("delete removed device: device disappeared")
		}
		return nil
	})
	return err
}

// HandleInternalInvalidateDeviceCache lets the Admin service invalidate the
// Core process-local identity cache before it permanently removes a student
// and that student's devices. It performs no database mutation.
func HandleInternalInvalidateDeviceCache(w http.ResponseWriter, r *http.Request) {
	if !requireInternalAuth(w, r) {
		return
	}
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid uuid", http.StatusBadRequest)
		return
	}
	deviceToStudentCache.Delete(deviceID)
	SetDevMode(deviceID, false)
	w.WriteHeader(http.StatusNoContent)
}
