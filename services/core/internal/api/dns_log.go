package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
)

var dnsApiKey = os.Getenv("DNS_API_KEY")
var ipIntelSem = make(chan struct{}, 100)
var errPermanentDnsLog = errors.New("permanent DNS log rejection")

var deviceToStudentCache sync.Map
var dnsReceiptCleanupMu sync.Mutex
var dnsReceiptLastCleanup time.Time

type DnsLogRequest struct {
	DeviceID string `json:"device_id"`
	Domain   string `json:"domain"`
	Blocked  bool   `json:"blocked"`
	IP       string `json:"ip"`
}

type DnsLogResponse struct {
	ID        int       `json:"id"`
	DeviceID  string    `json:"device_id"`
	Domain    string    `json:"domain"`
	QueriedAt time.Time `json:"queried_at"`
	Blocked   bool      `json:"blocked"`
}

func processDnsLogEntry(ctx context.Context, req DnsLogRequest) (DnsLogResponse, error) {
	return processDnsLogEntryWithMessageID(ctx, req, "")
}

func processDnsLogEntryWithMessageID(
	ctx context.Context,
	req DnsLogRequest,
	messageID string,
) (DnsLogResponse, error) {
	var resp DnsLogResponse

	deviceID, err := uuid.Parse(req.DeviceID)
	if err != nil {
		return resp, fmt.Errorf("%w: invalid device_id: %v", errPermanentDnsLog, err)
	}

	now := time.Now()

	// 1. Resolve device
	var studentID uuid.UUID
	if cached, ok := deviceToStudentCache.Load(deviceID); ok {
		studentID = cached.(uuid.UUID)
	} else {
		err = db.Pool.QueryRow(ctx,
			"SELECT student_id FROM devices WHERE id = $1", deviceID,
		).Scan(&studentID)

		if err != nil {
			// Device not found — attempt auto-enrollment
			autoStudentID, autoEnrolled := tryAutoEnroll(ctx, deviceID)
			if !autoEnrolled {
				return resp, fmt.Errorf("%w: device not found", errPermanentDnsLog)
			}
			studentID = autoStudentID
			deviceToStudentCache.Store(deviceID, studentID)
		} else {
			deviceToStudentCache.Store(deviceID, studentID)
		}
	}

	// 2. Insert once. Stream retries reuse message_id, so the receipt table
	// returns the original result without repeating broadcasts or scoring.
	logID, queriedAt, created, err := insertDnsLog(
		ctx,
		messageID,
		deviceID,
		req.Domain,
		req.Blocked,
		now,
	)
	if err != nil {
		if errors.Is(err, errPermanentDnsLog) {
			return resp, err
		}
		slog.Error("failed to insert dns log", "err", err)
		return resp, fmt.Errorf("internal server error")
	}
	if !created {
		return DnsLogResponse{
			ID:        logID,
			DeviceID:  deviceID.String(),
			Domain:    req.Domain,
			QueriedAt: queriedAt,
			Blocked:   req.Blocked,
		}, nil
	}
	maybeCleanDnsLogReceipts()

	// 3. Update device heartbeat and IP info
	if req.IP != "" {
		if _, err := db.Pool.Exec(ctx,
			"UPDATE devices SET last_checkin = $1, last_ip = $2 WHERE id = $3",
			now, req.IP, deviceID,
		); err != nil {
			slog.Error("dns_log: heartbeat update failed", "device_id", deviceID, "err", err)
		}

		// IP intelligence + scoring (async, semaphore-bounded)
		select {
		case ipIntelSem <- struct{}{}:
			SafeGo(func() {
				defer func() { <-ipIntelSem }()
				bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				ip := normalizedClientIP(req.IP)
				if !intel.IsPrivate(ip) {
					info, err := intel.Lookup(bgCtx, ip)
					if err != nil {
						slog.Error("dns_log: IP lookup failed", "ip", ip, "err", err)
					}
					if err == nil && info != nil {
						if _, dberr := db.Pool.Exec(bgCtx,
							"UPDATE devices SET last_asn = $1, last_ip_type = $2 WHERE id = $3",
							info.ASN, info.IPType, deviceID,
						); dberr != nil {
							slog.Error("dns_log: ASN update failed", "device_id", deviceID, "err", dberr)
						}
						if _, scerr := ScoreCheckin(bgCtx, deviceID, studentID, info, nil); scerr != nil {
							slog.Error("dns_log: score failed", "device_id", deviceID, "err", scerr)
						}
					} else {
						if _, scerr := ScoreCheckin(bgCtx, deviceID, studentID, nil, nil); scerr != nil {
							slog.Error("dns_log: score failed (no info)", "device_id", deviceID, "err", scerr)
						}
					}
				}
			})
		default:
			// Drop lookup if overloaded (graceful degradation)
		}
	}

	// 4. Broadcast DNS log to teacher via WebSocket
	broadcastDnsLog(ctx, deviceID, studentID, logID, req.Domain, req.Blocked, queriedAt)

	resp = DnsLogResponse{
		ID:        logID,
		DeviceID:  deviceID.String(),
		Domain:    req.Domain,
		QueriedAt: queriedAt,
		Blocked:   req.Blocked,
	}

	return resp, nil
}

func insertDnsLog(
	ctx context.Context,
	messageID string,
	deviceID uuid.UUID,
	domain string,
	blocked bool,
	queriedAt time.Time,
) (int, time.Time, bool, error) {
	if messageID == "" {
		var logID int
		err := db.Pool.QueryRow(ctx,
			"INSERT INTO dns_logs (device_id, domain, blocked, queried_at) VALUES ($1, $2, $3, $4) RETURNING id",
			deviceID, domain, blocked, queriedAt,
		).Scan(&logID)
		return logID, queriedAt, true, err
	}

	var logID int
	var storedAt time.Time
	err := db.Pool.QueryRow(ctx,
		`WITH claimed AS (
		     INSERT INTO dns_log_receipts
		         (message_id, log_id, device_id, domain, blocked, queried_at)
		     VALUES ($1, 0, $2, $3, $4, $5)
		     ON CONFLICT (message_id) DO NOTHING
		     RETURNING message_id
		 ), inserted AS (
		     INSERT INTO dns_logs (device_id, domain, blocked, queried_at)
		     SELECT $2, $3, $4, $5 FROM claimed
		     RETURNING id
		 ), finalized AS (
		     UPDATE dns_log_receipts AS receipt
		     SET log_id = inserted.id
		     FROM inserted
		     WHERE receipt.message_id = $1
		     RETURNING receipt.log_id, receipt.queried_at
		 )
		 SELECT log_id, queried_at FROM finalized`,
		messageID, deviceID, domain, blocked, queriedAt,
	).Scan(&logID, &storedAt)
	if err == nil {
		return logID, storedAt, true, nil
	}

	// A conflicting insert may have waited for another transaction. Query in
	// a new statement so Read Committed sees that transaction's receipt.
	var storedDeviceID uuid.UUID
	var storedDomain string
	var storedBlocked bool
	err = db.Pool.QueryRow(ctx,
		`SELECT log_id, device_id, domain, blocked, queried_at
		 FROM dns_log_receipts
		 WHERE message_id = $1`,
		messageID,
	).Scan(&logID, &storedDeviceID, &storedDomain, &storedBlocked, &storedAt)
	if err != nil {
		return 0, time.Time{}, false, err
	}
	if storedDeviceID != deviceID || storedDomain != domain || storedBlocked != blocked {
		return 0, time.Time{}, false, fmt.Errorf(
			"%w: message_id reused with different payload",
			errPermanentDnsLog,
		)
	}
	return logID, storedAt, false, nil
}

func maybeCleanDnsLogReceipts() {
	dnsReceiptCleanupMu.Lock()
	if time.Since(dnsReceiptLastCleanup) < time.Hour {
		dnsReceiptCleanupMu.Unlock()
		return
	}
	dnsReceiptLastCleanup = time.Now()
	dnsReceiptCleanupMu.Unlock()

	SafeGo(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := db.Pool.Exec(ctx,
			"DELETE FROM dns_log_receipts WHERE created_at < now() - INTERVAL '7 days'",
		); err != nil {
			slog.Error("dns receipt cleanup failed", "err", err)
		}
	})
}

func HandleDnsLog(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 4096)

	if !requireDnsKeyAuth(w, r) {
		return
	}

	var req DnsLogRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	resp, err := processDnsLogEntry(r.Context(), req)
	if err != nil {
		if strings.Contains(err.Error(), "invalid device_id") {
			http.Error(w, "invalid device_id", http.StatusBadRequest)
		} else if strings.Contains(err.Error(), "device not found") {
			http.Error(w, "device not found", http.StatusNotFound)
		} else {
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data": resp,
	})
}

func tryAutoEnroll(ctx context.Context, deviceID uuid.UUID) (uuid.UUID, bool) {
	var studentID uuid.UUID
	now := time.Now()
	err := db.Pool.QueryRow(ctx,
		`WITH eligible AS (
		    SELECT id, student_id
		    FROM enrollment_tokens
		    WHERE pre_device_id = $1
		      AND used_at IS NULL
		      AND expires_at > $2
		    FOR UPDATE
		), inserted AS (
		    INSERT INTO devices (id, student_id, udid, platform, last_checkin, status)
		    SELECT $1, student_id, $3, 'ios', $2, 'active'
		    FROM eligible
		    ON CONFLICT DO NOTHING
		    RETURNING id
		), consumed AS (
		    UPDATE enrollment_tokens AS token
		    SET used_at = $2, device_id = $1
		    FROM eligible, inserted
		    WHERE token.id = eligible.id
		      AND inserted.id = $1
		      AND token.used_at IS NULL
		    RETURNING eligible.student_id
		)
		SELECT student_id FROM consumed`,
		deviceID, now, deviceID.String(),
	).Scan(&studentID)
	if err != nil {
		slog.Warn("auto-enroll: atomic consume unavailable", "device_id", deviceID, "err", err)
		return uuid.Nil, false
	}

	slog.Info("auto-enrolled device via dns log", "device_id", deviceID, "student_id", studentID)
	return studentID, true
}

func broadcastDnsLog(ctx context.Context, deviceID, studentID uuid.UUID, logID int, domain string, blocked bool, ts time.Time) {
	// Find the teacher (created_by of the student)
	var teacherID uuid.UUID
	err := db.Pool.QueryRow(ctx,
		"SELECT created_by FROM users WHERE id = $1", studentID,
	).Scan(&teacherID)
	if err != nil {
		slog.Error("broadcast dns_log: failed to find teacher", "student_id", studentID, "err", err)
		return
	}

	payload := map[string]interface{}{
		"type": "dns_log",
		"data": map[string]interface{}{
			"id":         logID,
			"device_id":  deviceID.String(),
			"domain":     domain,
			"queried_at": ts.Format(time.RFC3339),
			"blocked":    blocked,
		},
	}

	GlobalHub.Broadcast(teacherID.String(), MustMarshal(payload))
}
