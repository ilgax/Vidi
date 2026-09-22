package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"

	"core/internal/db"
	"core/internal/fcm"
	"core/internal/security"
)

const dnsRetryTTL = 5 * time.Minute
const dnsRetryCooldown = time.Minute
const dnsRetryColumns = `id, device_id, requested_by, status, requested_at, expires_at, received_at, completed_at`

type DNSRetryRequest struct {
	ID          uuid.UUID  `json:"id"`
	DeviceID    uuid.UUID  `json:"device_id"`
	RequestedBy uuid.UUID  `json:"requested_by"`
	Status      string     `json:"status"`
	RequestedAt time.Time  `json:"requested_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	ReceivedAt  *time.Time `json:"received_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

type DNSRetryReport struct {
	RequestID uuid.UUID `json:"request_id"`
	Status    string    `json:"status"`
}

func scanDNSRetryRequest(row scanner) (DNSRetryRequest, error) {
	var s DNSRetryRequest
	err := row.Scan(&s.ID, &s.DeviceID, &s.RequestedBy, &s.Status, &s.RequestedAt, &s.ExpiresAt, &s.ReceivedAt, &s.CompletedAt)
	return s, err
}

func dnsRetryRequestStatus(s DNSRetryRequest, now time.Time) string {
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

func dnsRetryReportStatus(s DNSRetryRequest, report DNSRetryReport, now time.Time) (string, error) {
	if report.RequestID != s.ID {
		return "", errors.New("request mismatch")
	}
	if s.CompletedAt != nil {
		return s.Status, nil
	}
	if !now.Before(s.ExpiresAt) {
		return "expired", nil
	}
	if !oneOf(report.Status, "received", "checking", "recovered", "still_degraded", "check_failed") {
		return "", errors.New("invalid DNS retry result")
	}
	if report.Status == "received" && s.ReceivedAt != nil {
		return s.Status, nil
	}
	return report.Status, nil
}

func dnsRetryActivity(ctx context.Context, executor sqlExecutor, s DNSRetryRequest, event string, at time.Time) error {
	_, err := executor.Exec(ctx, `INSERT INTO audit_events (actor_id, actor_role, action, target_type, target_id, created_at)
        VALUES ($1, 'teacher', $2, 'device', $3, $4)`, s.RequestedBy.String(), "teacher.dns_retry."+event, s.DeviceID.String(), at)
	return err
}

func expireDNSRetryRequests(ctx context.Context, executor sqlExecutor, deviceID uuid.UUID, now time.Time) error {
	_, err := executor.Exec(ctx, `WITH expired AS (
        UPDATE dns_retry_requests SET status = 'expired', completed_at = $2
        WHERE device_id = $1 AND completed_at IS NULL AND expires_at <= $2 RETURNING requested_by, device_id
    ) INSERT INTO audit_events (actor_id, actor_role, action, target_type, target_id, created_at)
        SELECT requested_by::text, 'teacher', 'teacher.dns_retry.expired', 'device', device_id::text, $2 FROM expired`, deviceID, now)
	return err
}

var sendDNSRetryNudge = fcm.SendDNSRetryNudge

// HandleTeacherCreateDNSRetry is the durable teacher-side "Retry DNS check"
// request. It only exists while the device reports degraded DNS protection on
// a validated non-VPN Internet connection (server-derived dns_status).
func HandleTeacherCreateDNSRetry(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := authorizedVPNDevice(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	var request DNSRetryRequest
	var token *string
	created := false
	responseCode := http.StatusAccepted
	operationID, err := acceptDeviceOperation(r, deviceID, "dns_retry", struct{}{}, &responseCode, func(executor sqlExecutor) error {
		var platform string
		var protectionJSON []byte
		var lastDNS *time.Time
		var resumedAt *time.Time
		if err := executor.QueryRow(r.Context(), `SELECT platform, push_token, protection_health,
            last_dns_at, dns_monitoring_resumed_at
            FROM devices WHERE id = $1 AND removed_at IS NULL FOR UPDATE`,
			deviceID,
		).Scan(&platform, &token, &protectionJSON, &lastDNS, &resumedAt); err != nil {
			return err
		}
		if platform != "android" {
			responseCode = http.StatusConflict
			return errors.New("android device required")
		}
		var protection *ProtectionHealth
		if len(protectionJSON) > 0 {
			var decoded ProtectionHealth
			if err := json.Unmarshal(protectionJSON, &decoded); err == nil {
				protection = &decoded
			}
		}
		if dnsStatus(now, lastDNS, protection, resumedAt) != dnsStatusDegraded {
			responseCode = http.StatusConflict
			return errors.New("DNS protection is not degraded")
		}
		if err := expireDNSRetryRequests(r.Context(), executor, deviceID, now); err != nil {
			return err
		}
		latest, err := scanDNSRetryRequest(executor.QueryRow(r.Context(), `SELECT `+dnsRetryColumns+`
            FROM dns_retry_requests WHERE device_id = $1 ORDER BY requested_at DESC LIMIT 1`, deviceID))
		if err == nil {
			request = latest
			if latest.CompletedAt == nil {
				return nil
			}
			if now.Sub(latest.RequestedAt) < dnsRetryCooldown {
				responseCode = http.StatusTooManyRequests
				return nil
			}
		} else if !isNoRows(err) {
			return err
		}
		request = DNSRetryRequest{ID: uuid.New(), DeviceID: deviceID, RequestedBy: teacherFromCtx(r.Context()).ID,
			Status: "requested", RequestedAt: now, ExpiresAt: now.Add(dnsRetryTTL)}
		if _, err := executor.Exec(r.Context(), `INSERT INTO dns_retry_requests
            (id, device_id, requested_by, status, requested_at, expires_at) VALUES ($1,$2,$3,'requested',$4,$5)`,
			request.ID, deviceID, request.RequestedBy, now, request.ExpiresAt); err != nil {
			return err
		}
		if err := dnsRetryActivity(r.Context(), executor, request, "requested", now); err != nil {
			return err
		}
		if _, err := executor.Exec(r.Context(), `DELETE FROM dns_retry_requests WHERE device_id = $1 AND id IN (
            SELECT id FROM dns_retry_requests WHERE device_id = $1 AND completed_at IS NOT NULL
            ORDER BY requested_at DESC OFFSET 99)`, deviceID); err != nil {
			return err
		}
		created = true
		return nil
	}, func() uuid.UUID { return request.ID }, func(executor sqlExecutor, source uuid.UUID) error {
		var err error
		request, err = scanDNSRetryRequest(executor.QueryRow(r.Context(), `SELECT `+dnsRetryColumns+` FROM dns_retry_requests WHERE id=$1 AND device_id=$2`, source, deviceID))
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
		_ = sendDNSRetryNudge(ctx, *token)
		cancel()
	}
	request.Status = dnsRetryRequestStatus(request, now)
	writeJSONMeta(w, responseCode, request, operationMetadata(operationID))
}

func HandleTeacherGetDNSRetry(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := authorizedVPNDevice(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	if err := expireDNSRetryRequests(r.Context(), db.Pool, deviceID, now); err != nil {
		http.Error(w, "DNS retry unavailable", http.StatusServiceUnavailable)
		return
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT `+dnsRetryColumns+`
        FROM dns_retry_requests WHERE device_id = $1 ORDER BY requested_at DESC LIMIT 20`, deviceID)
	if err != nil {
		http.Error(w, "DNS retry unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	requests := make([]DNSRetryRequest, 0)
	for rows.Next() {
		s, err := scanDNSRetryRequest(rows)
		if err != nil {
			http.Error(w, "DNS retry unavailable", http.StatusServiceUnavailable)
			return
		}
		s.Status = dnsRetryRequestStatus(s, now)
		requests = append(requests, s)
	}
	if rows.Err() != nil {
		http.Error(w, "DNS retry unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSONMeta(w, http.StatusOK, requests, map[string]any{"server_time": time.Now().UTC()})
}

func pendingDNSRetry(ctx context.Context, deviceID uuid.UUID, now time.Time) (*DNSRetryRequest, error) {
	if err := expireDNSRetryRequests(ctx, dbForContext(ctx), deviceID, now); err != nil {
		return nil, err
	}
	s, err := scanDNSRetryRequest(dbForContext(ctx).QueryRow(ctx, `SELECT `+dnsRetryColumns+`
        FROM dns_retry_requests WHERE device_id = $1 AND completed_at IS NULL AND expires_at > $2`, deviceID, now))
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// Uses the same signed HMAC device token validation as check-in.
func HandleDNSRetryReport(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 2048)
	deviceID, err := security.VerifyDeviceToken(r.Header.Get("X-Device-ID"), jwtSecret(), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		http.Error(w, "invalid device token", http.StatusUnauthorized)
		return
	}
	var report DNSRetryReport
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
		s, err := scanDNSRetryRequest(executor.QueryRow(r.Context(), `SELECT `+dnsRetryColumns+`
            FROM dns_retry_requests WHERE id = $1 AND device_id = $2 FOR UPDATE`, report.RequestID, deviceID))
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		status, err := dnsRetryReportStatus(s, report, now)
		if err != nil {
			code = http.StatusBadRequest
			return err
		}
		if status == "expired" {
			code = http.StatusGone
			return expireDNSRetryRequests(r.Context(), executor, deviceID, now)
		}
		if s.CompletedAt != nil {
			return nil
		}
		terminal := !oneOf(status, "received", "checking")
		if s.ReceivedAt == nil {
			if err := dnsRetryActivity(r.Context(), executor, s, "received", now); err != nil {
				return err
			}
		}
		if terminal {
			if err := dnsRetryActivity(r.Context(), executor, s, status, now); err != nil {
				return err
			}
		}
		_, err = executor.Exec(r.Context(), `UPDATE dns_retry_requests SET status = $2,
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
