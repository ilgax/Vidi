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
	"sync"
	"time"

	"core/internal/db"
	"core/internal/fcm"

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
	return e.AcknowledgeEvent != nil && hasMeaningfulCommandUUID(e.AcknowledgeEvent.CommandUUID)
}

func hasMeaningfulCommandUUID(value *string) bool {
	return value != nil && strings.TrimSpace(*value) != ""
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
		if udid == "" {
			http.Error(w, "missing device identifier", http.StatusBadRequest)
			return
		}
		// Every valid Connect is first resolved to its Vidi iOS enrollment and
		// recorded as a contact. This intentionally precedes command-result
		// parsing so malformed, unknown, or failed command reports cannot erase
		// the device contact established by the authenticated webhook.
		var contact iosConnectContact
		contact, processErr = handleConnect(ctx, udid)
		if processErr == nil && !contact.removed && event.isCommandResult() {
			processErr = handleAcknowledge(ctx, raw, udid)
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
	err = withDBTransaction(ctx, func(tx sqlExecutor) error {
		// Match transfer/deletion lock order before consuming the reserved token
		// or inserting a device whose student FK would otherwise form a cycle.
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended(student_id::text, 0))
			 FROM enrollment_tokens WHERE pre_device_id = $1`, preDeviceID,
		); err != nil {
			return fmt.Errorf("lock enrollment student: %w", err)
		}
		now := time.Now()
		return tx.QueryRow(ctx,
			`WITH eligible AS (
		    SELECT id, student_id, pre_device_id, ios_dns_config, dns_credential_hash, dns_credential_created_at
		    FROM enrollment_tokens
		    WHERE pre_device_id = $1
		      AND (target_platform = 'ios' OR target_platform IS NULL)
		      AND (COALESCE(ios_dns_config->>'auth_mode','mtls_legacy') <> 'url_credential_v2' OR dns_credential_hash IS NOT NULL)
		      AND reserved_at IS NOT NULL
		      AND used_at IS NULL
		      AND expires_at > $3
		      AND EXISTS (
			      SELECT 1 FROM users
			      WHERE users.id = enrollment_tokens.student_id
			        AND users.role = 'student'
			        AND users.is_active = TRUE
		      )
		    FOR UPDATE
		), consumed AS (
		    UPDATE enrollment_tokens AS token
		    SET used_at = $3, device_id = eligible.pre_device_id
		    FROM eligible
		    WHERE token.id = eligible.id
		    RETURNING eligible.student_id, eligible.pre_device_id, eligible.ios_dns_config, eligible.dns_credential_hash, eligible.dns_credential_created_at
		), ensured AS (
			INSERT INTO devices (id, student_id, udid, platform, last_management_checkin, ios_dns_config, dns_credential_hash, dns_credential_created_at)
			SELECT pre_device_id, student_id, $2, 'ios', $3, ios_dns_config, dns_credential_hash, dns_credential_created_at
		    FROM consumed
		    ON CONFLICT DO NOTHING
		)
		SELECT student_id FROM consumed`,
			preDeviceID, udid, now,
		).Scan(&studentID)
	})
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
	slog.Info("mdm enrolled device", "event_type", "mdm.authenticated", "device_id", preDeviceID, "udid", udid, "student_id", studentID)
	RecordBlackbox(ctx, preDeviceID, "management", "mdm.authenticated", "info", map[string]any{})
	return nil
}

func handleTokenUpdate(ctx context.Context, udid string) error {
	var deviceID, studentID uuid.UUID
	var removedAt *time.Time
	var platform string
	err := db.Pool.QueryRow(ctx,
		`SELECT id, student_id, removed_at, platform FROM devices WHERE udid = $1`, udid,
	).Scan(&deviceID, &studentID, &removedAt, &platform)
	if err != nil {
		return fmt.Errorf("find device for token update: %w", err)
	}
	if removedAt != nil {
		return nil
	}

	tag, err := db.Pool.Exec(ctx,
		"UPDATE devices SET last_management_checkin = $1, management_ready_at = CASE WHEN platform = 'ios' THEN COALESCE(management_ready_at, $1) ELSE management_ready_at END WHERE udid = $2 AND removed_at IS NULL",
		time.Now(), udid,
	)
	if err != nil {
		slog.Error("mdm tokenupdate failed", "udid", udid, "err", err)
		return fmt.Errorf("update token heartbeat: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("update token heartbeat: device not found")
	}
	// A real MDM TokenUpdate is management contact: recover offline state.
	ResolveOfflineAlert(ctx, deviceID, studentID)

	if platform == "ios" {
		scheduleIOSPostEnrollmentReconcile(ctx, deviceID, udid, "TokenUpdate")
	}

	return nil
}

var iosBootstrapCommandStates = []string{
	CommandStateQueued,
	CommandStatePending,
	CommandStateNotNow,
}

type iosConnectContact struct {
	deviceID  uuid.UUID
	studentID uuid.UUID
	removed   bool
}

type iosPostEnrollmentKey struct {
	deviceID     uuid.UUID
	enrollmentID string
}

// A Connect heartbeat can arrive much more frequently than the bounded
// reconciliation worker completes. This map suppresses duplicate process-local
// workers only; command/profile state in PostgreSQL remains the correctness
// authority across processes and restarts.
var iosPostEnrollmentInFlight sync.Map

var iosPostEnrollmentReconcileFunc = runIOSPostEnrollmentReconcile

func runIOSPostEnrollmentReconcile(ctx context.Context, deviceID uuid.UUID, enrollmentID, source string) {
	if err := retryIOSBootstrap(ctx, deviceID, enrollmentID); err != nil {
		slog.Warn("mdm post-enrollment: iOS bootstrap did not complete", "source", source, "device_id", deviceID, "enrollment_id", enrollmentID, "err", err)
	}
}

// scheduleIOSPostEnrollmentReconcile runs the shared bounded recovery path for
// both TokenUpdate and Connect. The database-backed command/profile checks make
// the operation idempotent, while the in-flight key prevents every heartbeat
// from creating another long-lived worker in this process.
func scheduleIOSPostEnrollmentReconcile(ctx context.Context, deviceID uuid.UUID, enrollmentID, source string) {
	key := iosPostEnrollmentKey{deviceID: deviceID, enrollmentID: enrollmentID}
	if _, loaded := iosPostEnrollmentInFlight.LoadOrStore(key, struct{}{}); loaded {
		return
	}

	pool := dbForContext(ctx)
	worker := iosPostEnrollmentReconcileFunc
	SafeGo(func() {
		defer iosPostEnrollmentInFlight.Delete(key)
		bgCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		bgCtx = withDBPool(bgCtx, pool)
		worker(bgCtx, deviceID, enrollmentID, source)
	})
}

// ensureIOSBootstrap queues the minimum post-enrollment reports. The persisted
// report/timestamp checks prevent every later TokenUpdate from re-requesting
// inventory. Only in-flight commands suppress a missing durable report;
// acknowledged, failed, or absent commands remain eligible for a retry.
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

var retryBootstrapFunc = ensureIOSBootstrap

func retryIOSBootstrap(ctx context.Context, deviceID uuid.UUID, enrollmentID string) error {
	var lastErr error
	for attempt, delay := range bootstrapRetryDelays {
		if err := waitForMDMRetry(ctx, delay); err != nil {
			return err
		}
		err := retryBootstrapFunc(ctx, deviceID, enrollmentID)
		if err == nil {
			return nil
		}
		lastErr = err
		if !errors.Is(err, errTransientNanoEnqueue) || attempt == len(bootstrapRetryDelays)-1 {
			return err
		}
		slog.Warn("mdm tokenupdate: retrying transient iOS bootstrap", "device_id", deviceID, "attempt", attempt+2)
	}
	return lastErr
}

var bootstrapRetryDelays = []time.Duration{0, 2 * time.Second, 10 * time.Second, 30 * time.Second}

var waitForMDMRetry = func(ctx context.Context, delay time.Duration) error {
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

func handleConnect(ctx context.Context, udid string) (iosConnectContact, error) {
	var contact iosConnectContact
	var deviceID, studentID uuid.UUID
	var platform string
	var removedAt *time.Time
	err := db.Pool.QueryRow(ctx,
		"SELECT id, student_id, platform, removed_at FROM devices WHERE udid = $1", udid,
	).Scan(&deviceID, &studentID, &platform, &removedAt)
	if err != nil {
		return contact, fmt.Errorf("find connected device: %w", err)
	}
	if platform != "ios" {
		return contact, fmt.Errorf("connected device is not iOS")
	}
	contact.deviceID = deviceID
	contact.studentID = studentID
	if removedAt != nil {
		contact.removed = true
		return contact, nil
	}

	now := time.Now()
	tag, err := db.Pool.Exec(ctx,
		"UPDATE devices SET last_management_checkin = $1, management_ready_at = COALESCE(management_ready_at, $1) WHERE id = $2 AND platform = 'ios' AND removed_at IS NULL",
		now, deviceID,
	)
	if err != nil {
		slog.Error("mdm connect: heartbeat update failed", "device_id", deviceID, "err", err)
		return contact, fmt.Errorf("update connected device heartbeat: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return contact, fmt.Errorf("update connected device heartbeat: device disappeared or was removed")
	}
	// A real MDM Connect is management contact: recover offline state on this
	// exact request instead of waiting for the next monitor sweep.
	ResolveOfflineAlert(ctx, deviceID, studentID)

	// A valid Connect is sufficient to recover a lost TokenUpdate webhook. The
	// worker is scheduled after the durable contact/readiness update and does not
	// wait on NanoMDM or profile retries in the webhook request.
	scheduleIOSPostEnrollmentReconcile(ctx, deviceID, udid, "Connect")

	// NanoMDM's webhook peer/proxy address identifies the MDM service, not the
	// iPhone's public address. Do not persist it or derive IP intelligence from
	// it; authenticated DoH check-ins own last_ip/ASN.
	return contact, nil
}

func handleCheckOut(ctx context.Context, udid string) error {
	var deviceID, studentID uuid.UUID
	err := db.Pool.QueryRow(ctx, "SELECT id, student_id FROM devices WHERE udid = $1", udid).Scan(&deviceID, &studentID)
	if err != nil {
		return fmt.Errorf("find checked-out device: %w", err)
	}
	if err := markDeviceRemoved(ctx, deviceID, studentID, "mdm checkout"); err != nil {
		return fmt.Errorf("mark device removed: %w", err)
	}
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
