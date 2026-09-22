package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"core/internal/db"
	"core/internal/fcm"
	"core/internal/security"
)

const vpnRequestTTL = 5 * time.Minute
const vpnRequestCooldown = time.Minute
const vpnRequestColumns = `id, device_id, requested_by, status, requested_at, expires_at, received_at, completed_at`

type VPNRecoveryRequest struct {
	ID          uuid.UUID  `json:"id"`
	DeviceID    uuid.UUID  `json:"device_id"`
	RequestedBy uuid.UUID  `json:"requested_by"`
	Status      string     `json:"status"`
	RequestedAt time.Time  `json:"requested_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	ReceivedAt  *time.Time `json:"received_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

type VPNRecoveryReport struct {
	RequestID    uuid.UUID `json:"request_id"`
	Status       string    `json:"status"`
	TunnelActive bool      `json:"tunnel_active"`
}

func scanVPNRequest(row scanner) (VPNRecoveryRequest, error) {
	var s VPNRecoveryRequest
	err := row.Scan(&s.ID, &s.DeviceID, &s.RequestedBy, &s.Status, &s.RequestedAt, &s.ExpiresAt, &s.ReceivedAt, &s.CompletedAt)
	return s, err
}

func vpnRequestStatus(s VPNRecoveryRequest, now time.Time) string {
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

func vpnReportStatus(s VPNRecoveryRequest, report VPNRecoveryReport, now time.Time) (string, error) {
	if report.RequestID != s.ID {
		return "", errors.New("request mismatch")
	}
	if s.CompletedAt != nil {
		return s.Status, nil
	}
	if !now.Before(s.ExpiresAt) {
		return "expired", nil
	}
	if !oneOf(report.Status, "received", "recovering", "succeeded", "already_running", "consent_required",
		"background_start_restricted", "monitoring_not_expected", "failed") {
		return "", errors.New("invalid recovery result")
	}
	if oneOf(report.Status, "succeeded", "already_running") && !report.TunnelActive {
		return "", errors.New("fresh active tunnel confirmation required")
	}
	if report.Status == "received" && s.ReceivedAt != nil {
		return s.Status, nil
	}
	return report.Status, nil
}

func vpnActivity(ctx context.Context, executor sqlExecutor, s VPNRecoveryRequest, event string, at time.Time) error {
	_, err := executor.Exec(ctx, `INSERT INTO audit_events (actor_id, actor_role, action, target_type, target_id, created_at)
        VALUES ($1, 'teacher', $2, 'device', $3, $4)`, s.RequestedBy.String(), "teacher.vpn_restart."+event, s.DeviceID.String(), at)
	return err
}

func expireVPNRequests(ctx context.Context, executor sqlExecutor, deviceID uuid.UUID, now time.Time) error {
	// Expiry and its single final activity record commit together, including for offline devices viewed by a teacher.
	_, err := executor.Exec(ctx, `WITH expired AS (
        UPDATE vpn_recovery_requests SET status = 'expired', completed_at = $2
        WHERE device_id = $1 AND completed_at IS NULL AND expires_at <= $2 RETURNING requested_by, device_id
    ) INSERT INTO audit_events (actor_id, actor_role, action, target_type, target_id, created_at)
        SELECT requested_by::text, 'teacher', 'teacher.vpn_restart.expired', 'device', device_id::text, $2 FROM expired`, deviceID, now)
	return err
}

var sendVPNRecoveryNudge = fcm.SendVPNRecoveryNudge

func authorizedVPNDevice(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return uuid.Nil, false
	}
	owned, err := deviceOwned(r.Context(), db.Pool, id, teacherFromCtx(r.Context()))
	if err != nil {
		http.Error(w, "device unavailable", http.StatusServiceUnavailable)
		return uuid.Nil, false
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return uuid.Nil, false
	}
	return id, true
}

func HandleTeacherCreateVPNRecovery(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := authorizedVPNDevice(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	var request VPNRecoveryRequest
	var token *string
	var notificationVisible bool
	created := false
	responseCode := http.StatusAccepted
	operationID, err := acceptDeviceOperation(r, deviceID, "vpn_recovery", struct{}{}, &responseCode, func(executor sqlExecutor) error {
		// The device lock serializes first requests too, when there is no request row to lock yet.
		var platform string
		var capability int
		if err := executor.QueryRow(r.Context(), `SELECT platform, push_token,
            COALESCE((protection_health->'vpn_recovery'->>'capability_version')::int, 0),
            COALESCE((protection_health->'vpn_recovery'->>'recovery_notifications_enabled')::bool, false)
            FROM devices WHERE id = $1 AND removed_at IS NULL FOR UPDATE`, deviceID).Scan(&platform, &token, &capability, &notificationVisible); err != nil {
			return err
		}
		if platform != "android" || capability < 2 {
			responseCode = http.StatusConflict
			return errors.New("install a VPN recovery v2 Android build and check in first")
		}
		if err := expireVPNRequests(r.Context(), executor, deviceID, now); err != nil {
			return err
		}
		latest, err := scanVPNRequest(executor.QueryRow(r.Context(), `SELECT `+vpnRequestColumns+`
            FROM vpn_recovery_requests WHERE device_id = $1 ORDER BY requested_at DESC LIMIT 1`, deviceID))
		if err == nil {
			request = latest
			if latest.CompletedAt == nil {
				return nil
			}
			if now.Sub(latest.RequestedAt) < vpnRequestCooldown {
				responseCode = http.StatusTooManyRequests
				return nil
			}
		} else if !isNoRows(err) {
			return err
		}
		request = VPNRecoveryRequest{ID: uuid.New(), DeviceID: deviceID, RequestedBy: teacherFromCtx(r.Context()).ID,
			Status: "requested", RequestedAt: now, ExpiresAt: now.Add(vpnRequestTTL)}
		if _, err := executor.Exec(r.Context(), `INSERT INTO vpn_recovery_requests
            (id, device_id, requested_by, status, requested_at, expires_at) VALUES ($1,$2,$3,'requested',$4,$5)`,
			request.ID, deviceID, request.RequestedBy, now, request.ExpiresAt); err != nil {
			return err
		}
		if err := vpnActivity(r.Context(), executor, request, "requested", now); err != nil {
			return err
		}
		// Keep bounded per-device request history. Immutable normal audit retention stays under existing policy.
		if _, err := executor.Exec(r.Context(), `DELETE FROM vpn_recovery_requests WHERE device_id = $1 AND id IN (
            SELECT id FROM vpn_recovery_requests WHERE device_id = $1 AND completed_at IS NOT NULL
            ORDER BY requested_at DESC OFFSET 99)`, deviceID); err != nil {
			return err
		}
		created = true
		return nil
	}, func() uuid.UUID { return request.ID }, func(executor sqlExecutor, source uuid.UUID) error {
		var err error
		request, err = scanVPNRequest(executor.QueryRow(r.Context(), `SELECT `+vpnRequestColumns+` FROM vpn_recovery_requests WHERE id=$1 AND device_id=$2`, source, deviceID))
		return err
	})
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
	// Delivery is best effort; the stored request is never marked successful by push.
	if created && token != nil && *token != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		_ = sendVPNRecoveryNudge(ctx, *token, notificationVisible)
		cancel()
	}
	request.Status = vpnRequestStatus(request, now)
	writeJSONMeta(w, responseCode, request, operationMetadata(operationID))
}

func HandleTeacherGetVPNRecovery(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := authorizedVPNDevice(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	if err := expireVPNRequests(r.Context(), db.Pool, deviceID, now); err != nil {
		http.Error(w, "recovery unavailable", http.StatusServiceUnavailable)
		return
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT `+vpnRequestColumns+`
        FROM vpn_recovery_requests WHERE device_id = $1 ORDER BY requested_at DESC LIMIT 20`, deviceID)
	if err != nil {
		http.Error(w, "recovery unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	requests := make([]VPNRecoveryRequest, 0)
	for rows.Next() {
		s, err := scanVPNRequest(rows)
		if err != nil {
			http.Error(w, "recovery unavailable", http.StatusServiceUnavailable)
			return
		}
		s.Status = vpnRequestStatus(s, now)
		requests = append(requests, s)
	}
	if rows.Err() != nil {
		http.Error(w, "recovery unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSONMeta(w, http.StatusOK, requests, map[string]any{"server_time": time.Now().UTC()})
}

func pendingVPNRecovery(ctx context.Context, deviceID uuid.UUID, now time.Time) (*VPNRecoveryRequest, error) {
	if err := expireVPNRequests(ctx, dbForContext(ctx), deviceID, now); err != nil {
		return nil, err
	}
	s, err := scanVPNRequest(dbForContext(ctx).QueryRow(ctx, `SELECT `+vpnRequestColumns+`
        FROM vpn_recovery_requests WHERE device_id = $1 AND completed_at IS NULL AND expires_at > $2`, deviceID, now))
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// Uses the same signed HMAC device token validation as check-in.
func HandleVPNRecoveryReport(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 2048)
	deviceID, err := security.VerifyDeviceToken(r.Header.Get("X-Device-ID"), jwtSecret(), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		http.Error(w, "invalid device token", http.StatusUnauthorized)
		return
	}
	var report VPNRecoveryReport
	if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
		http.Error(w, "invalid report", http.StatusBadRequest)
		return
	}
	code := http.StatusOK
	err = withDBTransaction(r.Context(), func(executor sqlExecutor) error {
		var platform string
		if err := executor.QueryRow(r.Context(), `SELECT platform FROM devices WHERE id = $1 AND removed_at IS NULL FOR UPDATE`, deviceID).Scan(&platform); err != nil {
			return err
		}
		if platform != "android" {
			code = http.StatusBadRequest
			return errors.New("android device required")
		}
		s, err := scanVPNRequest(executor.QueryRow(r.Context(), `SELECT `+vpnRequestColumns+`
            FROM vpn_recovery_requests WHERE id = $1 AND device_id = $2 FOR UPDATE`, report.RequestID, deviceID))
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		status, err := vpnReportStatus(s, report, now)
		if err != nil {
			code = http.StatusBadRequest
			return err
		}
		if status == "expired" {
			code = http.StatusGone
			return expireVPNRequests(r.Context(), executor, deviceID, now)
		}
		if s.CompletedAt != nil {
			return nil
		}
		terminal := !oneOf(status, "received", "recovering")
		if s.ReceivedAt == nil {
			if err := vpnActivity(r.Context(), executor, s, "received", now); err != nil {
				return err
			}
		}
		if terminal {
			if err := vpnActivity(r.Context(), executor, s, status, now); err != nil {
				return err
			}
		}
		_, err = executor.Exec(r.Context(), `UPDATE vpn_recovery_requests SET status = $2,
            received_at = COALESCE(received_at, $3), completed_at = CASE WHEN $4 THEN $3 ELSE NULL END WHERE id = $1`, s.ID, status, now, terminal)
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
	writeJSON(w, code, report.RequestID.String())
}
