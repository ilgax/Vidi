package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"core/internal/db"
)

// deviceRequest is a short-lived teacher request (VPN recovery, DNS retry)
// that the device picks up on its authenticated check-in and reports back on.
type deviceRequest struct {
	ID          uuid.UUID  `json:"id"`
	DeviceID    uuid.UUID  `json:"device_id"`
	RequestedBy uuid.UUID  `json:"requested_by"`
	Status      string     `json:"status"`
	RequestedAt time.Time  `json:"requested_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	ReceivedAt  *time.Time `json:"received_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

type (
	VPNRecoveryRequest = deviceRequest
	DNSRetryRequest    = deviceRequest
)

const deviceRequestColumns = `id, device_id, requested_by, status, requested_at, expires_at, received_at, completed_at`

// deviceRequestKind holds what differs between request types. table and
// action are trusted constants, never request input.
type deviceRequestKind struct {
	table       string
	action      string
	ttl         time.Duration
	cooldown    time.Duration
	unavailable string
	// inProgress lists the non-terminal statuses a device may report.
	inProgress []string
}

func scanDeviceRequest(row scanner) (deviceRequest, error) {
	var s deviceRequest
	err := row.Scan(&s.ID, &s.DeviceID, &s.RequestedBy, &s.Status, &s.RequestedAt, &s.ExpiresAt, &s.ReceivedAt, &s.CompletedAt)
	return s, err
}

func deviceRequestStatus(s deviceRequest, now time.Time) string {
	if s.CompletedAt != nil {
		return s.Status
	}
	if !now.Before(s.ExpiresAt) {
		return "expired"
	}
	if s.Status == "requested" && now.Sub(s.RequestedAt) >= 10*time.Second {
		return "waiting_for_device"
	}
	return s.Status
}

// reportStatus applies the shared report rules; valid lists the statuses the
// device may send for this kind.
func reportStatus(s deviceRequest, requestID uuid.UUID, status string, now time.Time, valid ...string) (string, error) {
	if requestID != s.ID {
		return "", errors.New("request mismatch")
	}
	if s.CompletedAt != nil {
		return s.Status, nil
	}
	if !now.Before(s.ExpiresAt) {
		return "expired", nil
	}
	if !slices.Contains(valid, status) {
		return "", errors.New("invalid report status")
	}
	if status == "received" && s.ReceivedAt != nil {
		return s.Status, nil
	}
	return status, nil
}

func (k deviceRequestKind) activity(ctx context.Context, executor sqlExecutor, s deviceRequest, event string, at time.Time) error {
	_, err := executor.Exec(ctx, `INSERT INTO audit_events (actor_id, actor_role, action, target_type, target_id, created_at)
        VALUES ($1, 'teacher', $2, 'device', $3, $4)`, s.RequestedBy.String(), k.action+"."+event, s.DeviceID.String(), at)
	return err
}

// expire closes overdue requests together with their single final audit record.
func (k deviceRequestKind) expire(ctx context.Context, executor sqlExecutor, deviceID uuid.UUID, now time.Time) error {
	_, err := executor.Exec(ctx, `WITH expired AS (
        UPDATE `+k.table+` SET status = 'expired', completed_at = $2
        WHERE device_id = $1 AND completed_at IS NULL AND expires_at <= $2 RETURNING requested_by, device_id
    ) INSERT INTO audit_events (actor_id, actor_role, action, target_type, target_id, created_at)
        SELECT requested_by::text, 'teacher', $3, 'device', device_id::text, $2 FROM expired`, deviceID, now, k.action+".expired")
	return err
}

// create runs inside the device operation transaction after the kind's own
// precondition. It returns the open request, or a new one unless the cooldown
// since the last completed request has not elapsed (responseCode 429).
func (k deviceRequestKind) create(r *http.Request, executor sqlExecutor, deviceID uuid.UUID, now time.Time, request *deviceRequest, responseCode *int) (bool, error) {
	ctx := r.Context()
	if err := k.expire(ctx, executor, deviceID, now); err != nil {
		return false, err
	}
	latest, err := scanDeviceRequest(executor.QueryRow(ctx, `SELECT `+deviceRequestColumns+`
        FROM `+k.table+` WHERE device_id = $1 ORDER BY requested_at DESC LIMIT 1`, deviceID))
	if err == nil {
		*request = latest
		if latest.CompletedAt == nil {
			return false, nil
		}
		if now.Sub(latest.RequestedAt) < k.cooldown {
			*responseCode = http.StatusTooManyRequests
			return false, nil
		}
	} else if !isNoRows(err) {
		return false, err
	}
	*request = deviceRequest{ID: uuid.New(), DeviceID: deviceID, RequestedBy: teacherFromCtx(ctx).ID,
		Status: "requested", RequestedAt: now, ExpiresAt: now.Add(k.ttl)}
	if _, err := executor.Exec(ctx, `INSERT INTO `+k.table+`
        (id, device_id, requested_by, status, requested_at, expires_at) VALUES ($1,$2,$3,'requested',$4,$5)`,
		request.ID, deviceID, request.RequestedBy, now, request.ExpiresAt); err != nil {
		return false, err
	}
	if err := k.activity(ctx, executor, *request, "requested", now); err != nil {
		return false, err
	}
	// Keep bounded per-device request history. Audit retention is separate.
	if _, err := executor.Exec(ctx, `DELETE FROM `+k.table+` WHERE device_id = $1 AND id IN (
        SELECT id FROM `+k.table+` WHERE device_id = $1 AND completed_at IS NOT NULL
        ORDER BY requested_at DESC OFFSET 99)`, deviceID); err != nil {
		return false, err
	}
	return true, nil
}

func (k deviceRequestKind) replay(r *http.Request, executor sqlExecutor, deviceID, source uuid.UUID) (deviceRequest, error) {
	return scanDeviceRequest(executor.QueryRow(r.Context(), `SELECT `+deviceRequestColumns+` FROM `+k.table+` WHERE id=$1 AND device_id=$2`, source, deviceID))
}

// respondCreate writes the create response. A 409 set by the precondition
// survives a transaction error; any other failure becomes 503.
func respondCreate(w http.ResponseWriter, err error, responseCode int, request deviceRequest, operationID string, now time.Time) {
	if err != nil {
		if errors.Is(err, errOperationIntentConflict) {
			responseCode = http.StatusConflict
		} else if errors.Is(err, errOperationKeyInvalid) {
			responseCode = http.StatusBadRequest
		} else if responseCode != http.StatusConflict {
			responseCode = http.StatusServiceUnavailable
		}
		http.Error(w, http.StatusText(responseCode), responseCode)
		return
	}
	if responseCode == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "60")
	}
	request.Status = deviceRequestStatus(request, now)
	writeJSONMeta(w, responseCode, request, operationMetadata(operationID))
}

func (k deviceRequestKind) handleList(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := authorizedVPNDevice(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	if err := k.expire(r.Context(), db.Pool, deviceID, now); err != nil {
		http.Error(w, k.unavailable, http.StatusServiceUnavailable)
		return
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT `+deviceRequestColumns+`
        FROM `+k.table+` WHERE device_id = $1 ORDER BY requested_at DESC LIMIT 20`, deviceID)
	if err != nil {
		http.Error(w, k.unavailable, http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	requests := make([]deviceRequest, 0)
	for rows.Next() {
		s, err := scanDeviceRequest(rows)
		if err != nil {
			http.Error(w, k.unavailable, http.StatusServiceUnavailable)
			return
		}
		s.Status = deviceRequestStatus(s, now)
		requests = append(requests, s)
	}
	if rows.Err() != nil {
		http.Error(w, k.unavailable, http.StatusServiceUnavailable)
		return
	}
	writeJSONMeta(w, http.StatusOK, requests, map[string]any{"server_time": time.Now().UTC()})
}

// pending returns the open request delivered on check-in, if any.
func (k deviceRequestKind) pending(ctx context.Context, deviceID uuid.UUID, now time.Time) (*deviceRequest, error) {
	if err := k.expire(ctx, dbForContext(ctx), deviceID, now); err != nil {
		return nil, err
	}
	s, err := scanDeviceRequest(dbForContext(ctx).QueryRow(ctx, `SELECT `+deviceRequestColumns+`
        FROM `+k.table+` WHERE device_id = $1 AND completed_at IS NULL AND expires_at > $2`, deviceID, now))
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// applyReport records a device report. status maps the stored request to the
// reported status for this kind, or rejects the report.
func (k deviceRequestKind) applyReport(w http.ResponseWriter, r *http.Request, deviceID, requestID uuid.UUID, status func(deviceRequest, time.Time) (string, error)) {
	code := http.StatusOK
	err := withDBTransaction(r.Context(), func(executor sqlExecutor) error {
		var platform string
		if err := executor.QueryRow(r.Context(), `SELECT platform FROM devices WHERE id = $1 AND removed_at IS NULL FOR UPDATE`, deviceID).Scan(&platform); err != nil {
			return err
		}
		if platform != "android" {
			code = http.StatusBadRequest
			return errors.New("android device required")
		}
		s, err := scanDeviceRequest(executor.QueryRow(r.Context(), `SELECT `+deviceRequestColumns+`
            FROM `+k.table+` WHERE id = $1 AND device_id = $2 FOR UPDATE`, requestID, deviceID))
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		next, err := status(s, now)
		if err != nil {
			code = http.StatusBadRequest
			return err
		}
		if next == "expired" {
			code = http.StatusGone
			return k.expire(r.Context(), executor, deviceID, now)
		}
		if s.CompletedAt != nil {
			return nil
		}
		terminal := next != "received" && !slices.Contains(k.inProgress, next)
		if s.ReceivedAt == nil {
			if err := k.activity(r.Context(), executor, s, "received", now); err != nil {
				return err
			}
		}
		if terminal {
			if err := k.activity(r.Context(), executor, s, next, now); err != nil {
				return err
			}
		}
		_, err = executor.Exec(r.Context(), `UPDATE `+k.table+` SET status = $2,
            received_at = COALESCE(received_at, $3), completed_at = CASE WHEN $4 THEN $3 ELSE NULL END WHERE id = $1`, s.ID, next, now, terminal)
		return err
	})
	if err != nil {
		if isNoRows(err) {
			code = http.StatusNotFound
		} else if code == http.StatusOK {
			code = http.StatusServiceUnavailable
		}
		http.Error(w, http.StatusText(code), code)
		return
	}
	writeJSON(w, code, requestID.String())
}
