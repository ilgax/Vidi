package api

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"vidi-core/internal/db"
	"vidi-core/internal/intel"

	"github.com/google/uuid"
)

var nanomdmWebhookKey = os.Getenv("NANOMDM_WEBHOOK_KEY")

type MdmEvent struct {
	Topic        string `json:"topic"`
	EnrollmentID string `json:"enrollment_id"` // device UDID
	RawPayload   string `json:"raw_payload"`
}

func HandleMdmEvent(w http.ResponseWriter, r *http.Request) {
	if nanomdmWebhookKey != "" && r.URL.Query().Get("key") != nanomdmWebhookKey {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var event MdmEvent
	if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	if event.EnrollmentID == "" {
		w.WriteHeader(http.StatusOK)
		return
	}

	ctx := r.Context()
	udid := event.EnrollmentID

	switch event.Topic {
	case "mdm.Authenticate":
		handleAuthenticate(ctx, udid)
	case "mdm.TokenUpdate":
		handleTokenUpdate(ctx, udid)
	case "mdm.Connect":
		handleConnect(ctx, udid, r.Header.Get("X-Forwarded-For"))
	case "mdm.CheckOut":
		handleCheckOut(ctx, udid)
	default:
		slog.Debug("mdm webhook: unhandled topic", "topic", event.Topic)
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func handleAuthenticate(ctx context.Context, udid string) {
	// 1. Get identity cert from nano_devices
	var certPem string
	err := db.Pool.QueryRow(ctx, "SELECT identity_cert FROM nano_devices WHERE id = $1", udid).Scan(&certPem)
	if err != nil {
		slog.Error("mdm authenticate: failed to get cert", "udid", udid, "err", err)
		return
	}

	// 2. Parse cert to get pre_device_id (CN)
	cn, err := extractCN(certPem)
	if err != nil {
		slog.Error("mdm authenticate: failed to extract CN", "udid", udid, "err", err)
		return
	}
	preDeviceID, err := uuid.Parse(cn)
	if err != nil {
		slog.Error("mdm authenticate: invalid CN UUID", "udid", udid, "cn", cn)
		return
	}

	// 3. Find enrollment token
	var studentID uuid.UUID
	err = db.Pool.QueryRow(ctx,
		"SELECT student_id FROM enrollment_tokens WHERE pre_device_id = $1 AND used_at IS NULL AND expires_at > now()",
		preDeviceID,
	).Scan(&studentID)
	if err != nil {
		slog.Warn("mdm authenticate: no valid token", "pre_device_id", preDeviceID, "err", err)
		return
	}

	// 4. Create device
	_, err = db.Pool.Exec(ctx,
		"INSERT INTO devices (id, student_id, udid, platform, last_checkin, status) VALUES ($1, $2, $3, 'ios', $4, 'active') ON CONFLICT DO NOTHING",
		preDeviceID, studentID, udid, time.Now(),
	)
	if err != nil {
		slog.Error("mdm authenticate: failed to create device", "err", err)
		return
	}

	// 5. Mark token as used
	_, _ = db.Pool.Exec(ctx, "UPDATE enrollment_tokens SET used_at = $1, device_id = $2 WHERE pre_device_id = $3", time.Now(), preDeviceID, preDeviceID)

	slog.Info("mdm enrolled device", "udid", udid, "student_id", studentID)
}

func handleTokenUpdate(ctx context.Context, udid string) {
	_, err := db.Pool.Exec(ctx,
		"UPDATE devices SET last_checkin = $1, status = CASE WHEN status = 'removed' THEN 'active' ELSE status END WHERE udid = $2",
		time.Now(), udid,
	)
	if err != nil {
		slog.Error("mdm tokenupdate failed", "udid", udid, "err", err)
	}
}

func handleConnect(ctx context.Context, udid string, forwardedIP string) {
	// 1. Resolve device
	var deviceID, studentID uuid.UUID
	err := db.Pool.QueryRow(ctx, "SELECT id, student_id FROM devices WHERE udid = $1", udid).Scan(&deviceID, &studentID)
	if err != nil {
		return
	}

	now := time.Now()
	_, _ = db.Pool.Exec(ctx, "UPDATE devices SET last_checkin = $1 WHERE id = $2", now, deviceID)

	// 2. IP scoring (if we have an IP)
	ip := forwardedIP
	if ip != "" {
		if idx := strings.LastIndex(ip, ":"); idx != -1 {
			ip = ip[:idx]
		}

		go func() {
			info, _ := intel.Lookup(context.Background(), ip)
			if info != nil {
				_, _ = db.Pool.Exec(context.Background(),
					"UPDATE devices SET last_ip = $1, last_asn = $2, last_ip_type = $3 WHERE id = $4",
					ip, info.ASN, info.IPType, deviceID,
				)
				_, _ = ScoreCheckin(context.Background(), deviceID, studentID, info)
			} else {
				_, _ = ScoreCheckin(context.Background(), deviceID, studentID, nil)
			}
		}()
	} else {
		_, _ = ScoreCheckin(ctx, deviceID, studentID, nil)
	}
}

func handleCheckOut(ctx context.Context, udid string) {
	var deviceID, studentID uuid.UUID
	err := db.Pool.QueryRow(ctx, "SELECT id, student_id FROM devices WHERE udid = $1", udid).Scan(&deviceID, &studentID)
	if err != nil {
		return
	}

	now := time.Now()
	_, _ = db.Pool.Exec(ctx, "UPDATE devices SET status = 'removed' WHERE id = $1", deviceID)

	// Fire removed alert
	alertID := uuid.New()
	_, _ = db.Pool.Exec(ctx,
		"INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged) VALUES ($1, $2, 'removed', 4, $3, false)",
		alertID, deviceID, now,
	)

	broadcastAlert(ctx, studentID, alertID, deviceID, "removed", 4, now)
}

func extractCN(certPem string) (string, error) {
	block, _ := pem.Decode([]byte(certPem))
	if block == nil {
		return "", fmt.Errorf("failed to decode PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", err
	}
	return cert.Subject.CommonName, nil
}
