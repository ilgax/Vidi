package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	errDevicePurgeNotFound   = errors.New("device not found")
	errDevicePurgeNotRemoved = errors.New("device is not removed")
)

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
