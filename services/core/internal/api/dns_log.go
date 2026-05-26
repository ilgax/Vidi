package api

import (
	"context"
	"encoding/json"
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

var deviceToStudentCache sync.Map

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
	var resp DnsLogResponse

	deviceID, err := uuid.Parse(req.DeviceID)
	if err != nil {
		return resp, fmt.Errorf("invalid device_id: %w", err)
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
			autoEnrolled := tryAutoEnroll(ctx, deviceID)
			if !autoEnrolled {
				return resp, fmt.Errorf("device not found")
			}
			// Re-read student_id after auto-enrollment
			err = db.Pool.QueryRow(ctx,
				"SELECT student_id FROM devices WHERE id = $1", deviceID,
			).Scan(&studentID)
			if err != nil {
				slog.Error("auto-enroll: failed to re-read student_id", "device_id", deviceID, "err", err)
			} else {
				deviceToStudentCache.Store(deviceID, studentID)
			}
		} else {
			deviceToStudentCache.Store(deviceID, studentID)
		}
	}

	// 2. Insert into dns_logs hypertable
	var logID int
	err = db.Pool.QueryRow(ctx,
		"INSERT INTO dns_logs (device_id, domain, blocked, queried_at) VALUES ($1, $2, $3, $4) RETURNING id",
		deviceID, req.Domain, req.Blocked, now,
	).Scan(&logID)
	if err != nil {
		slog.Error("failed to insert dns log", "err", err)
		return resp, fmt.Errorf("internal server error")
	}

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
				ip := req.IP
				if idx := strings.LastIndex(ip, ":"); idx != -1 {
					ip = ip[:idx]
				}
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
	broadcastDnsLog(ctx, deviceID, studentID, logID, req.Domain, req.Blocked, now)

	resp = DnsLogResponse{
		ID:        logID,
		DeviceID:  deviceID.String(),
		Domain:    req.Domain,
		QueriedAt: now,
		Blocked:   req.Blocked,
	}

	return resp, nil
}

func HandleDnsLog(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 4096)

	if dnsApiKey != "" && r.Header.Get("X-DNS-Key") != dnsApiKey {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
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

func tryAutoEnroll(ctx context.Context, deviceID uuid.UUID) bool {
	// Look for an unused enrollment token with matching pre_device_id
	var tokenID, studentID uuid.UUID
	err := db.Pool.QueryRow(ctx,
		`SELECT id, student_id FROM enrollment_tokens
		 WHERE pre_device_id = $1 AND used_at IS NULL AND expires_at > now()`,
		deviceID,
	).Scan(&tokenID, &studentID)
	if err != nil {
		return false
	}

	// Create the device (ON CONFLICT DO NOTHING handles race conditions)
	now := time.Now()
	_, err = db.Pool.Exec(ctx,
		`INSERT INTO devices (id, student_id, udid, platform, last_checkin, status)
		 VALUES ($1, $2, $3, 'ios', $4, 'active')
		 ON CONFLICT DO NOTHING`,
		deviceID, studentID, deviceID.String(), now,
	)
	if err != nil {
		slog.Error("auto-enroll: failed to create device", "device_id", deviceID, "err", err)
		return false
	}

	// Mark token as used
	if _, err := db.Pool.Exec(ctx,
		"UPDATE enrollment_tokens SET used_at = $1, device_id = $2 WHERE id = $3",
		now, deviceID, tokenID,
	); err != nil {
		slog.Error("auto-enroll: failed to mark token used", "token_id", tokenID, "err", err)
	}

	slog.Info("auto-enrolled device via dns log", "device_id", deviceID, "student_id", studentID)
	return true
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
