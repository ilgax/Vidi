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
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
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

const maxNanoWebhookBody int64 = 4 << 20

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

type MdmEvent struct {
	Topic            string              `json:"topic"`
	CheckinEvent     *MdmEnrollmentEvent `json:"checkin_event"`
	AcknowledgeEvent *MdmAcknowledgeInfo `json:"acknowledge_event"`
}

type MdmAcknowledgeInfo struct {
	CommandUUID  *string `json:"command_uuid,omitempty"`
	Status       string  `json:"status,omitempty"`
	RawPayload   string  `json:"raw_payload,omitempty"`
	EnrollmentID string  `json:"enrollment_id,omitempty"`
	UDID         string  `json:"udid,omitempty"`
	IDs          *struct {
		ID string `json:"id"`
	} `json:"ids,omitempty"`
}

type MdmEnrollmentEvent struct {
	EnrollmentID string `json:"enrollment_id"`
	UDID         string `json:"udid"`
	RawPayload   string `json:"raw_payload,omitempty"`
	IDs          *struct {
		ID string `json:"id"`
	} `json:"ids,omitempty"`
}

func (e MdmEvent) enrollmentID() string {
	// NanoMDM v0.9.0 normalizes the enrollment identifier into ids.id and
	// includes that nested value on command-result webhooks. Prefer it over
	// the raw UDID/enrollment fields so correlation uses NanoMDM's identity.
	if e.AcknowledgeEvent != nil {
		if e.AcknowledgeEvent.IDs != nil && e.AcknowledgeEvent.IDs.ID != "" {
			return normalizeNanoEnrollmentID(e.AcknowledgeEvent.IDs.ID)
		}
		if e.AcknowledgeEvent.EnrollmentID != "" {
			return normalizeNanoEnrollmentID(e.AcknowledgeEvent.EnrollmentID)
		}
		if e.AcknowledgeEvent.UDID != "" {
			return normalizeNanoEnrollmentID(e.AcknowledgeEvent.UDID)
		}
	}
	if e.CheckinEvent != nil {
		if e.CheckinEvent.IDs != nil && e.CheckinEvent.IDs.ID != "" {
			return normalizeNanoEnrollmentID(e.CheckinEvent.IDs.ID)
		}
		if e.CheckinEvent.EnrollmentID != "" {
			return normalizeNanoEnrollmentID(e.CheckinEvent.EnrollmentID)
		}
		if e.CheckinEvent.UDID != "" {
			return normalizeNanoEnrollmentID(e.CheckinEvent.UDID)
		}
	}
	return ""
}

// NanoMDM preserves the normalized enrollment ID as an opaque string. Vidi
// trims transport whitespace but does not case-fold it or reinterpret user
// channel IDs, which may contain the device:user separator.
func normalizeNanoEnrollmentID(value string) string {
	return strings.TrimSpace(value)
}

func (e MdmEvent) isCommandResult() bool {
	return e.AcknowledgeEvent != nil &&
		(e.AcknowledgeEvent.CommandUUID != nil || e.AcknowledgeEvent.RawPayload != "")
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
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request entity too large", http.StatusRequestEntityTooLarge)
			return nil, false
		}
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
	limitBody(w, r, maxNanoWebhookBody)

	raw, ok := verifyWebhookSignature(w, r)
	if !ok {
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))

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
			http.Error(w, "missing device identifier", http.StatusBadRequest)
			return
		}
		processErr = handleAuthenticate(ctx, udid, event.CheckinEvent)
	case "mdm.TokenUpdate":
		if udid == "" {
			http.Error(w, "missing device identifier", http.StatusBadRequest)
			return
		}
		processErr = handleTokenUpdate(ctx, udid)
	case "mdm.Connect":
		// Command results (mdm.Connect with an acknowledge_event carrying a
		// command_uuid) are parsed against the raw payload; the old flat
		// heartbeat path remains for check-ins without command reports.
		if event.isCommandResult() {
			if udid == "" {
				http.Error(w, "missing command-result enrollment identity", http.StatusBadRequest)
				return
			}
			processErr = handleAcknowledge(ctx, raw, udid)
		} else if udid == "" {
			http.Error(w, "missing device identifier", http.StatusBadRequest)
			return
		} else {
			processErr = handleConnect(ctx, udid, requestClientIP(r))
		}
	case "mdm.CheckOut":
		if udid == "" {
			http.Error(w, "missing device identifier", http.StatusBadRequest)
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
		// NanoMDM stores the DeviceLock command and delivers it on the device's
		// next check-in. Delivery is not confirmed by enqueueing alone, so the
		// dashboard keeps showing pending reconciliation until the device
		// applies the lock command.
		if err := enqueueIOSDeviceLock(r.Context(), deviceID, udid, "", ""); err != nil {
			slog.Error("mdm lock: enqueue failed", "udid", udid, "err", err)
			http.Error(w, "mdm fail", http.StatusInternalServerError)
			return
		}
		slog.Info("mdm lock: enqueued", "udid", udid)

	} else if platform == "android" && pushToken != nil && *pushToken != "" {
		// Content-free nudge: the lock state itself is never sent over
		// unauthenticated FCM — the device checks in and applies the
		// authoritative state from the authenticated response.
		SafeGo(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			fcm.SendSilent(ctx, *pushToken, map[string]string{"action": "checkin"})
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
			fcm.SendSilent(ctx, *pushToken, map[string]string{"action": "checkin"})
		})
	}

	slog.Info("device unlock triggered", "id", deviceID)
	w.WriteHeader(http.StatusOK)
}

// ── Webhook Handlers ─────────────────────────────────────────────────────────

func handleAuthenticate(ctx context.Context, udid string, events ...*MdmEnrollmentEvent) error {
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
	if len(events) > 0 && events[0] != nil && events[0].RawPayload != "" {
		if fields, parseErr := parseMDMRawPayload(events[0].RawPayload); parseErr == nil {
			if updateErr := updateCanonicalIOSFields(ctx, preDeviceID, fields); updateErr != nil {
				// Authenticate metadata is optional; a metadata write must not make
				// Apple retry an otherwise successful enrollment.
				slog.Warn("mdm authenticate: optional device metadata was not stored", "device_id", preDeviceID, "err", updateErr)
			}
		} else {
			slog.Warn("mdm authenticate: optional raw payload could not be parsed", "device_id", preDeviceID, "err", parseErr)
		}
	}
	slog.Info("mdm enrolled device", "udid", udid, "student_id", studentID)
	return nil
}

func handleTokenUpdate(ctx context.Context, udid string) error {
	var deviceID uuid.UUID
	var deviceStatus string
	err := db.Pool.QueryRow(ctx,
		`SELECT id, status FROM devices WHERE udid = $1`, udid,
	).Scan(&deviceID, &deviceStatus)
	if err != nil {
		return fmt.Errorf("find device for token update: %w", err)
	}
	if deviceStatus == "removed" {
		return nil
	}

	tag, err := db.Pool.Exec(ctx,
		"UPDATE devices SET last_checkin = $1 WHERE udid = $2 AND status <> 'removed'",
		time.Now(), udid,
	)
	if err != nil {
		slog.Error("mdm tokenupdate failed", "udid", udid, "err", err)
		return fmt.Errorf("update token heartbeat: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("update token heartbeat: device not found")
	}

	// Once the device has completed the initial TokenUpdate, ensure the
	// Vidi Repair Web Clip profile is installed through NanoMDM. The install
	// is a separate managed profile, never part of the bootstrap profile.
	pool := dbForContext(ctx)
	SafeGo(func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		bgCtx = withDBPool(bgCtx, pool)
		if err := retryIOSBootstrap(bgCtx, deviceID, udid); err != nil {
			slog.Warn("mdm tokenupdate: iOS bootstrap did not complete", "device_id", deviceID, "enrollment_id", udid, "err", err)
		}
		if err := retryWebClipInstallation(bgCtx, deviceID, udid); err != nil {
			slog.Warn("mdm tokenupdate: web clip installation did not complete", "device_id", deviceID, "err", err)
		}
	})

	return nil
}

var iosBootstrapCommandStates = []string{
	CommandStateQueued,
	CommandStatePending,
	CommandStateNotNow,
	CommandStateAcked,
}

// ensureIOSBootstrap queues the minimum post-enrollment reports. The persisted
// report/timestamp checks prevent every later TokenUpdate from re-requesting
// inventory, while failed commands remain eligible for a retry.
func ensureIOSBootstrap(ctx context.Context, deviceID uuid.UUID, enrollmentID string) error {
	requests := []struct {
		requestType string
		purpose     string
		plist       []byte
	}{
		{requestType: "DeviceInformation", purpose: CommandPurposeDeviceInformation, plist: DeviceInformationCommandPlist()},
		{requestType: "ProfileList", purpose: CommandPurposeProfileList, plist: ProfileListCommandPlist()},
	}
	for _, request := range requests {
		seen, err := bootstrapCommandSeen(ctx, deviceID, request.requestType, request.purpose)
		if err != nil {
			return err
		}
		if seen {
			continue
		}
		if _, err := enqueueCommand(ctx, deviceID, enrollmentID, request.plist, request.purpose, ""); err != nil && !errors.Is(err, errCommandDuplicatePending) {
			return err
		}
	}
	return nil
}

func bootstrapCommandSeen(ctx context.Context, deviceID uuid.UUID, requestType, purpose string) (bool, error) {
	var seen bool
	var persisted string
	switch requestType {
	case "DeviceInformation":
		persisted = "EXISTS(SELECT 1 FROM mdm_inventory WHERE device_id = $1)"
	case "ProfileList":
		persisted = "EXISTS(SELECT 1 FROM mdm_profile_list_inventory WHERE device_id = $1) OR EXISTS(SELECT 1 FROM mdm_profiles WHERE device_id = $1 AND last_profile_list_at IS NOT NULL)"
	default:
		return false, fmt.Errorf("unsupported iOS bootstrap request type %q", requestType)
	}
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT `+persisted+` OR EXISTS(
			SELECT 1 FROM mdm_commands
			WHERE device_id = $1 AND purpose = $2 AND request_type = $3
			  AND state = ANY($4::text[])
		)`,
		deviceID, purpose, requestType, iosBootstrapCommandStates,
	).Scan(&seen)
	if err != nil {
		return false, fmt.Errorf("check iOS bootstrap state: %w", err)
	}
	return seen, nil
}

func retryIOSBootstrap(ctx context.Context, deviceID uuid.UUID, enrollmentID string) error {
	var lastErr error
	for attempt, delay := range webClipRetryDelays {
		if err := waitForWebClipRetry(ctx, delay); err != nil {
			return err
		}
		if err := ensureIOSBootstrap(ctx, deviceID, enrollmentID); err == nil {
			return nil
		} else {
			lastErr = err
			if !errors.Is(err, errTransientNanoEnqueue) || attempt == len(webClipRetryDelays)-1 {
				return err
			}
			slog.Warn("mdm tokenupdate: retrying transient iOS bootstrap", "device_id", deviceID, "attempt", attempt+2)
		}
	}
	return lastErr
}

// ensureWebClipInstalled enqueues the Web Clip profile for a freshly
// enrolled device unless an equivalent install is already in flight. It
// returns enqueue errors so the bounded retry wrapper can distinguish
// transient NanoMDM failures from permanent command errors.
func ensureWebClipInstalled(ctx context.Context, deviceID uuid.UUID, enrollmentID string) error {
	exists, err := pendingCommandExists(ctx, deviceID, CommandPurposeWebClipInstall, "com.vidi.repair.webclip")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	state, err := profileStateFor(ctx, deviceID, "com.vidi.repair.webclip")
	if err != nil {
		return err
	}
	if state == profileStateCurrent {
		// A current profile already carries the repair URL. Keep it stable
		// across repeated TokenUpdate events; only rebuild when the stored
		// capability is no longer active.
		if token, err := recoverRepairTokenFromCommand(ctx, deviceID); err != nil || token != "" {
			return err
		}
	}
	repairURL, err := repairURLForDevice(ctx, deviceID)
	if err != nil {
		return err
	}
	desired := desiredProfiles()[0]
	command, err := InstallProfileCommandPlistOrBuild(desired, repairURL)
	if err != nil {
		return err
	}
	if _, err := enqueueCommand(ctx, deviceID, enrollmentID, command, desired.Purpose, desired.Identifier); err != nil {
		return err
	}
	return nil
}

var webClipRetryDelays = []time.Duration{0, 2 * time.Second, 10 * time.Second, 30 * time.Second}

var waitForWebClipRetry = func(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var ensureWebClipInstalledFunc = ensureWebClipInstalled

func retryWebClipInstallation(ctx context.Context, deviceID uuid.UUID, enrollmentID string) error {
	var lastErr error
	for attempt, delay := range webClipRetryDelays {
		if err := waitForWebClipRetry(ctx, delay); err != nil {
			return err
		}
		err := ensureWebClipInstalledFunc(ctx, deviceID, enrollmentID)
		if err == nil {
			return nil
		}
		lastErr = err
		if !errors.Is(err, errTransientNanoEnqueue) || attempt == len(webClipRetryDelays)-1 {
			return err
		}
		slog.Warn("mdm tokenupdate: retrying transient web clip enqueue", "device_id", deviceID, "attempt", attempt+2)
	}
	return lastErr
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
	pool := dbForContext(ctx)
	if ip != "" && !intel.IsPrivate(ip) {
		SafeGo(func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			bgCtx = withDBPool(bgCtx, pool)
			info, err := intel.Lookup(bgCtx, ip)
			if err != nil {
				slog.Error("mdm connect: IP lookup failed", "ip", ip, "err", err)
			}
			var asn, ipType any
			if info != nil {
				asn, ipType = info.ASN, info.IPType
			}
			_, dberr := dbForContext(bgCtx).Exec(bgCtx,
				"UPDATE devices SET last_ip = $1, last_asn = $2, last_ip_type = $3 WHERE id = $4",
				ip, asn, ipType, deviceID,
			)
			if dberr != nil {
				slog.Error("mdm connect: IP update failed", "device_id", deviceID, "err", dberr)
			}
			if info != nil {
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
