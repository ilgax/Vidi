package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"core/internal/db"
	"core/internal/fcm"
	"core/internal/intel"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

var (
	nanomdmApiUrl     = envOr("NANOMDM_API_URL", "http://mdm:9000")
	nanomdmApiKey     = os.Getenv("NANOMDM_API_KEY")
	nanomdmWebhookKey = os.Getenv("NANOMDM_WEBHOOK_KEY")
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

type MdmEvent struct {
	Topic            string              `json:"topic"`
	CheckinEvent     *MdmEnrollmentEvent `json:"checkin_event"`
	AcknowledgeEvent *MdmEnrollmentEvent `json:"acknowledge_event"`
}

type MdmEnrollmentEvent struct {
	EnrollmentID string `json:"enrollment_id"`
	UDID         string `json:"udid"`
}

func (e MdmEvent) enrollmentID() string {
	if e.CheckinEvent != nil && e.CheckinEvent.EnrollmentID != "" {
		return e.CheckinEvent.EnrollmentID
	}
	if e.AcknowledgeEvent != nil && e.AcknowledgeEvent.EnrollmentID != "" {
		return e.AcknowledgeEvent.EnrollmentID
	}
	return ""
}

// verifyWebhookSignature validates the X-Hmac-Signature header sent by NanoMDM.
// Format: Base64-encoded HMAC-SHA256 of the raw request body.
// Fails closed when the shared secret is unset.
func verifyWebhookSignature(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if nanomdmWebhookKey == "" {
		slog.Error("mdm webhook: NANOMDM_WEBHOOK_KEY unset — rejecting event")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, false
	}

	sigHeader := r.Header.Get("X-Hmac-Signature")
	given, err := base64.StdEncoding.DecodeString(sigHeader)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, false
	}

	raw, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return nil, false
	}
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(raw))

	mac := hmac.New(sha256.New, []byte(nanomdmWebhookKey))
	mac.Write(raw)
	expected := mac.Sum(nil)

	if subtle.ConstantTimeCompare(given, expected) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	return raw, true
}

func HandleMdmEvent(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 65536)

	if _, ok := verifyWebhookSignature(w, r); !ok {
		return
	}

	var event MdmEvent
	if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	udid := event.enrollmentID()
	var processErr error

	switch event.Topic {
	case "mdm.Authenticate":
		if udid == "" {
			http.Error(w, "missing check-in enrollment_id", http.StatusBadRequest)
			return
		}
		processErr = handleAuthenticate(ctx, udid)
	case "mdm.TokenUpdate":
		if udid == "" {
			http.Error(w, "missing check-in enrollment_id", http.StatusBadRequest)
			return
		}
		processErr = handleTokenUpdate(ctx, udid)
	case "mdm.Connect":
		if udid == "" {
			http.Error(w, "missing acknowledge enrollment_id", http.StatusBadRequest)
			return
		}
		processErr = handleConnect(ctx, udid, r.Header.Get("X-Forwarded-For"))
	case "mdm.CheckOut":
		if udid == "" {
			http.Error(w, "missing check-in enrollment_id", http.StatusBadRequest)
			return
		}
		processErr = handleCheckOut(ctx, udid)
	default:
		slog.Debug("mdm webhook: unhandled topic", "topic", event.Topic)
	}
	if processErr != nil {
		slog.Error("mdm webhook: event processing failed", "topic", event.Topic, "udid", udid, "err", processErr)
		http.Error(w, "event processing failed", http.StatusServiceUnavailable)
		return
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

// ── Internal Device Management ───────────────────────────────────────────────

func HandleInternalDeviceLock(w http.ResponseWriter, r *http.Request) {
	if !requireInternalAuth(w, r) {
		return
	}
	limitBody(w, r, 2048)

	idStr := chi.URLParam(r, "id")
	deviceID, err := uuid.Parse(idStr)
	if err != nil {
		http.Error(w, "invalid uuid", http.StatusBadRequest)
		return
	}

	// 1. Get device info
	var udid, platform string
	var pushToken *string
	err = db.Pool.QueryRow(r.Context(), "SELECT udid, platform, push_token FROM devices WHERE id = $1", deviceID).Scan(&udid, &platform, &pushToken)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}

	if platform == "ios" {
		url := fmt.Sprintf("%s/v1/enqueue/%s/DeviceLock", nanomdmApiUrl, udid)
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, nil)
		if err != nil {
			slog.Error("mdm lock: build request failed", "udid", udid, "err", err)
			http.Error(w, "mdm fail", http.StatusInternalServerError)
			return
		}
		if nanomdmApiKey != "" {
			req.SetBasicAuth("nanomdm", nanomdmApiKey)
		}
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			slog.Error("mdm lock: enqueue failed", "udid", udid, "err", err)
			http.Error(w, "mdm fail", http.StatusInternalServerError)
			return
		}
		_ = resp.Body.Close()
		slog.Info("mdm lock: enqueued", "udid", udid)

	} else if platform == "android" && pushToken != nil && *pushToken != "" {
		payload := map[string]string{"action": "lock"}
		var body struct {
			LockedUntil string `json:"locked_until"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body.LockedUntil != "" {
			payload["until"] = body.LockedUntil
		}
		SafeGo(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			fcm.SendSilent(ctx, *pushToken, payload)
		})
		slog.Info("android lock fcm sent", "id", deviceID)
	}

	w.WriteHeader(http.StatusOK)
}

func HandleInternalDeviceUnlock(w http.ResponseWriter, r *http.Request) {
	if !requireInternalAuth(w, r) {
		return
	}
	idStr := chi.URLParam(r, "id")
	deviceID, err := uuid.Parse(idStr)
	if err != nil {
		http.Error(w, "invalid uuid", http.StatusBadRequest)
		return
	}

	var pushToken *string
	if err := db.Pool.QueryRow(r.Context(),
		"SELECT push_token FROM devices WHERE id = $1", deviceID,
	).Scan(&pushToken); err != nil {
		slog.Error("unlock: failed to read push_token", "device_id", deviceID, "err", err)
	}

	if pushToken != nil && *pushToken != "" {
		SafeGo(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			fcm.SendSilent(ctx, *pushToken, map[string]string{"action": "unlock"})
		})
	}

	slog.Info("device unlock triggered", "id", deviceID)
	w.WriteHeader(http.StatusOK)
}

// ── Webhook Handlers ─────────────────────────────────────────────────────────

func handleAuthenticate(ctx context.Context, udid string) error {
	var certPem string
	err := db.NanoMDMPool.QueryRow(ctx, "SELECT identity_cert FROM devices WHERE id = $1", udid).Scan(&certPem)
	if err != nil {
		slog.Error("mdm authenticate: failed to get cert", "udid", udid, "err", err)
		return fmt.Errorf("get identity certificate: %w", err)
	}

	cn, err := extractCN(certPem)
	if err != nil {
		slog.Error("mdm authenticate: failed to extract CN", "udid", udid, "err", err)
		return fmt.Errorf("extract identity common name: %w", err)
	}
	preDeviceID, err := uuid.Parse(cn)
	if err != nil {
		slog.Error("mdm authenticate: invalid CN UUID", "udid", udid, "cn", cn)
		return fmt.Errorf("parse identity common name: %w", err)
	}

	var studentID uuid.UUID
	now := time.Now()
	err = db.Pool.QueryRow(ctx,
		`WITH eligible AS (
		    SELECT id, student_id, pre_device_id
		    FROM enrollment_tokens
		    WHERE pre_device_id = $1
		      AND reserved_at IS NOT NULL
		      AND used_at IS NULL
		      AND expires_at > $3
		    FOR UPDATE
		), consumed AS (
		    UPDATE enrollment_tokens AS token
		    SET used_at = $3, device_id = eligible.pre_device_id
		    FROM eligible
		    WHERE token.id = eligible.id
		    RETURNING eligible.student_id, eligible.pre_device_id
		), ensured AS (
		    INSERT INTO devices (id, student_id, udid, platform, last_checkin, status)
		    SELECT pre_device_id, student_id, $2, 'ios', $3, 'active'
		    FROM consumed
		    ON CONFLICT DO NOTHING
		)
		SELECT student_id FROM consumed`,
		preDeviceID, udid, now,
	).Scan(&studentID)
	if err != nil {
		slog.Warn("mdm authenticate: reservation unavailable", "pre_device_id", preDeviceID, "err", err)
		return fmt.Errorf("consume enrollment reservation: %w", err)
	}
	slog.Info("mdm enrolled device", "udid", udid, "student_id", studentID)
	return nil
}

func handleTokenUpdate(ctx context.Context, udid string) error {
	tag, err := db.Pool.Exec(ctx,
		"UPDATE devices SET last_checkin = $1, status = CASE WHEN status = 'removed' THEN 'active' ELSE status END WHERE udid = $2",
		time.Now(), udid,
	)
	if err != nil {
		slog.Error("mdm tokenupdate failed", "udid", udid, "err", err)
		return fmt.Errorf("update token heartbeat: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("update token heartbeat: device not found")
	}
	return nil
}

func handleConnect(ctx context.Context, udid string, forwardedIP string) error {
	var deviceID, studentID uuid.UUID
	err := db.Pool.QueryRow(ctx, "SELECT id, student_id FROM devices WHERE udid = $1", udid).Scan(&deviceID, &studentID)
	if err != nil {
		return fmt.Errorf("find connected device: %w", err)
	}

	now := time.Now()
	tag, err := db.Pool.Exec(ctx, "UPDATE devices SET last_checkin = $1 WHERE id = $2", now, deviceID)
	if err != nil {
		slog.Error("mdm connect: heartbeat update failed", "device_id", deviceID, "err", err)
		return fmt.Errorf("update connected device heartbeat: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("update connected device heartbeat: device disappeared")
	}

	ip := normalizedClientIP(forwardedIP)
	if ip != "" {
		SafeGo(func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			info, err := intel.Lookup(bgCtx, ip)
			if err != nil {
				slog.Error("mdm connect: IP lookup failed", "ip", ip, "err", err)
			}
			if info != nil {
				_, dberr := db.Pool.Exec(bgCtx,
					"UPDATE devices SET last_ip = $1, last_asn = $2, last_ip_type = $3 WHERE id = $4",
					ip, info.ASN, info.IPType, deviceID,
				)
				if dberr != nil {
					slog.Error("mdm connect: IP update failed", "device_id", deviceID, "err", dberr)
				}
				if _, scerr := ScoreCheckin(bgCtx, deviceID, studentID, info, nil); scerr != nil {
					slog.Error("mdm connect: score failed", "device_id", deviceID, "err", scerr)
				}
			} else {
				if _, scerr := ScoreCheckin(bgCtx, deviceID, studentID, nil, nil); scerr != nil {
					slog.Error("mdm connect: score failed (no info)", "device_id", deviceID, "err", scerr)
				}
			}
		})
	} else {
		if _, err := ScoreCheckin(ctx, deviceID, studentID, nil, nil); err != nil {
			slog.Error("mdm connect: score failed", "device_id", deviceID, "err", err)
			return fmt.Errorf("score connected device: %w", err)
		}
	}
	return nil
}

func handleCheckOut(ctx context.Context, udid string) error {
	var deviceID, studentID uuid.UUID
	err := db.Pool.QueryRow(ctx, "SELECT id, student_id FROM devices WHERE udid = $1", udid).Scan(&deviceID, &studentID)
	if err != nil {
		return fmt.Errorf("find checked-out device: %w", err)
	}

	now := time.Now()
	tag, err := db.Pool.Exec(ctx, "UPDATE devices SET status = 'removed' WHERE id = $1", deviceID)
	if err != nil {
		slog.Error("mdm checkout: status update failed", "device_id", deviceID, "err", err)
		return fmt.Errorf("mark device removed: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("mark device removed: device disappeared")
	}

	alertID := uuid.New()
	tag, err = db.Pool.Exec(ctx,
		"INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged) VALUES ($1, $2, 'removed', 4, $3, false)",
		alertID, deviceID, now,
	)
	if err != nil {
		slog.Error("mdm checkout: alert insert failed", "device_id", deviceID, "err", err)
		return fmt.Errorf("insert removal alert: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("insert removal alert: no row inserted")
	}

	BroadcastAlert(ctx, studentID, alertID, deviceID, "removed", 4, now)
	return nil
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
