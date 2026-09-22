package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"core/internal/db"
	"core/internal/fcm"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── Shared device response type ───────────────────────────────────────────────

type deviceResponse struct {
	ID                        string     `json:"id"`
	StudentID                 string     `json:"student_id"`
	UDID                      string     `json:"udid"`
	Platform                  string     `json:"platform"`
	Name                      *string    `json:"name"`
	Model                     *string    `json:"model"`
	OsVersion                 *string    `json:"os_version"`
	LastCheckin               *time.Time `json:"last_checkin"`
	LastManagementCheckin     *time.Time `json:"last_management_checkin"`
	LastDNSAt                 *time.Time `json:"last_dns_at"`
	LastPrivateRelayAttemptAt *time.Time `json:"last_private_relay_attempt_at"`
	LastIP                    *string    `json:"last_ip"`
	LastASN                   *string    `json:"last_asn"`
	LastIPType                *string    `json:"last_ip_type"`
	GracePeriodMins           int        `json:"grace_period_mins,omitempty"`
	// Deprecated compatibility alias: strictly enrollment-only. It is derived
	// from removed_at and never reads the legacy status column.
	Status                     string                 `json:"status"`
	EnrollmentStatus           string                 `json:"enrollment_status"`
	RemovedAt                  *time.Time             `json:"removed_at,omitempty"`
	ManagementStatus           string                 `json:"management_status"`
	DNSStatus                  string                 `json:"dns_status"`
	VPNSuspected               bool                   `json:"vpn_suspected"`
	DevPortalBlocked           bool                   `json:"dev_portal_blocked"`
	PushToken                  *string                `json:"push_token,omitempty"`
	LockedUntil                *time.Time             `json:"locked_until"`
	LockMessage                *string                `json:"lock_message"`
	LockImageURL               *string                `json:"lock_image_url"`
	LockRevision               int64                  `json:"lock_revision"`
	CommandDelivery            string                 `json:"command_delivery,omitempty"`
	ProtectionHealth           *ProtectionHealth      `json:"protection_health"`
	ProtectionHealthReportedAt *time.Time             `json:"protection_health_reported_at"`
	Integrity                  *DeviceIntegrityDetail `json:"integrity"`
	IOS                        *iosDeviceStatus       `json:"ios,omitempty"`
	EnrolledAt                 time.Time              `json:"enrolled_at"`
	// Enrollment instance for Media Activity binding. Serialized only on the
	// enrollment response; omitempty keeps it off teacher device reads.
	EnrollmentGeneration string `json:"enrollment_generation,omitempty"`

	// integrityScanFields are the raw database destinations for the integrity
	// columns; they are not serialized. All six columns are nullable by
	// migration design, so every destination is nillable.
	integrityState             *string
	integrityVerdictJSON       []byte
	integrityLastAttemptedAt   *time.Time
	integrityLastSuccessAt     *time.Time
	integrityLastErrorCategory *string
	integrityLastErrorMessage  *string

	// Raw recovery-grace column, not serialized; only used to derive
	// dns_status.
	dnsMonitoringResumedAt *time.Time
}

// DeviceIntegrityDetail is the server-derived Play Integrity state exposed to
// the dashboard. It carries only normalized verdict names, never raw tokens.
type DeviceIntegrityDetail struct {
	State                   string     `json:"state"`
	AppRecognitionVerdict   string     `json:"app_recognition_verdict,omitempty"`
	DeviceIntegrityVerdicts []string   `json:"device_integrity_verdicts,omitempty"`
	VersionCode             int64      `json:"version_code,omitempty"`
	LastAttemptedAt         *time.Time `json:"last_attempted_at,omitempty"`
	LastSuccessAt           *time.Time `json:"last_success_at,omitempty"`
	LastErrorCategory       string     `json:"last_error_category,omitempty"`
	LastErrorMessage        string     `json:"last_error_message,omitempty"`
}

const deviceCols = `d.id, d.student_id, d.udid, d.platform, d.name, d.model, d.os_version,
	d.last_checkin, d.last_management_checkin, d.last_dns_at, d.last_ip, d.last_asn, d.last_ip_type, d.grace_period_mins,
	d.removed_at,
	EXISTS (SELECT 1 FROM alerts a WHERE a.device_id = d.id AND a.type = 'vpn_suspected' AND a.resolved_at IS NULL),
	d.dev_portal_blocked, d.push_token, d.locked_until, d.lock_message, d.lock_image_url,
	d.lock_revision, d.protection_health, d.protection_health_reported_at, d.enrolled_at,
	d.integrity_state, d.integrity_verdict_json, d.integrity_last_attempted_at,
	d.integrity_last_success_at, d.integrity_last_error_category, d.integrity_last_error_message,
	d.dns_monitoring_resumed_at, d.last_private_relay_attempt_at`

func scanDevice(s scanner) (*deviceResponse, error) {
	var d deviceResponse
	var id, studentID uuid.UUID
	var protectionHealthJSON []byte
	if err := s.Scan(
		&id, &studentID, &d.UDID, &d.Platform,
		&d.Name, &d.Model, &d.OsVersion,
		&d.LastCheckin, &d.LastManagementCheckin, &d.LastDNSAt, &d.LastIP, &d.LastASN, &d.LastIPType,
		&d.GracePeriodMins, &d.RemovedAt, &d.VPNSuspected, &d.DevPortalBlocked, &d.PushToken,
		&d.LockedUntil, &d.LockMessage, &d.LockImageURL, &d.LockRevision,
		&protectionHealthJSON, &d.ProtectionHealthReportedAt, &d.EnrolledAt,
		&d.integrityState, &d.integrityVerdictJSON, &d.integrityLastAttemptedAt,
		&d.integrityLastSuccessAt, &d.integrityLastErrorCategory, &d.integrityLastErrorMessage,
		&d.dnsMonitoringResumedAt,
		&d.LastPrivateRelayAttemptAt,
	); err != nil {
		return nil, err
	}
	if len(protectionHealthJSON) > 0 {
		var health ProtectionHealth
		if err := json.Unmarshal(protectionHealthJSON, &health); err != nil {
			return nil, err
		}
		d.ProtectionHealth = &health
	}
	// pgx may decode timestamps in the process's local zone. The persistent
	// Android sentinel must stay within RFC3339's year range when serialized.
	if d.LockedUntil != nil {
		value := d.LockedUntil.UTC()
		d.LockedUntil = &value
	}
	difyIntegrityResponse(&d)
	// Legacy suspicion rows are history after cutover, not current telemetry.
	if incidentsActive.Load() {
		d.VPNSuspected = false
	}
	// Independent signals: management online/offline derives from the real
	// control contact, DNS active/silent from last_dns_at. The legacy
	// last_checkin field is retained for backward compatibility and mirrors
	// the management contact timestamp (the pre-separation column was
	// refreshed by both DNS traffic and contact).
	d.LastCheckin = d.LastManagementCheckin
	d.EnrollmentStatus = "enrolled"
	if d.RemovedAt != nil {
		d.EnrollmentStatus = "removed"
	}
	// Keep the old response key only as an enrollment-only compatibility alias.
	d.Status = d.EnrollmentStatus
	d.ManagementStatus = managementStatus(time.Now(), d.LastManagementCheckin, d.EnrolledAt)
	d.DNSStatus = dnsStatus(time.Now(), d.LastDNSAt, d.ProtectionHealth, d.dnsMonitoringResumedAt)
	d.ID = id.String()
	d.StudentID = studentID.String()
	return &d, nil
}

// difyIntegrityResponse assembles the integrity detail from raw scan fields.
// NULL integrity rows (before any Integrity attempt) simply leave Integrity
// unset; the dashboard then shows no Integrity object.
func difyIntegrityResponse(d *deviceResponse) {
	if d.integrityState == nil || *d.integrityState == "" {
		return
	}
	detail := &DeviceIntegrityDetail{
		State:             *d.integrityState,
		LastAttemptedAt:   d.integrityLastAttemptedAt,
		LastSuccessAt:     d.integrityLastSuccessAt,
		LastErrorCategory: derefString(d.integrityLastErrorCategory),
		LastErrorMessage:  derefString(d.integrityLastErrorMessage),
	}
	if len(d.integrityVerdictJSON) > 0 {
		var verdicts struct {
			AppRecognition    string   `json:"app_recognition_verdict"`
			DeviceRecognition []string `json:"device_integrity_verdicts"`
			VersionCode       int64    `json:"version_code"`
		}
		if err := json.Unmarshal(d.integrityVerdictJSON, &verdicts); err == nil {
			detail.AppRecognitionVerdict = verdicts.AppRecognition
			detail.DeviceIntegrityVerdicts = verdicts.DeviceRecognition
			detail.VersionCode = verdicts.VersionCode
		}
	}
	d.Integrity = detail
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ── GET /api/teacher/devices ──────────────────────────────────────────────────

func HandleTeacherListDevices(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())

	var (
		rows pgx.Rows //nolint:gocritic
		err  error
	)
	if t.Role == "dev" {
		rows, err = db.Pool.Query(r.Context(),
			`SELECT `+deviceCols+` FROM devices d`)
	} else {
		rows, err = db.Pool.Query(r.Context(),
			`SELECT `+deviceCols+
				` FROM devices d
			 JOIN users u ON u.id = d.student_id
			 WHERE u.created_by = $1`,
			t.ID)
	}
	if err != nil {
		slog.Error("list devices: query failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	devices := make([]deviceResponse, 0)
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			slog.Error("list devices: scan failed", "err", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		devices = append(devices, *d)
	}
	if err := rows.Err(); err != nil {
		slog.Error("list devices: read failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	rows.Close()
	// Teacher requests retain one connection for their ownership gate. Drain
	// the device result before enrichment reuses that connection for SQL.
	for i := range devices {
		if devices[i].Platform == "ios" {
			attachIOSStatus(r.Context(), &devices[i])
		}
	}
	writeJSON(w, http.StatusOK, devices)
}

// ── GET /api/teacher/devices/{id} ────────────────────────────────────────────

func HandleTeacherGetDevice(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}

	row := db.Pool.QueryRow(r.Context(),
		`SELECT `+deviceCols+` FROM devices d WHERE d.id = $1`, deviceID)
	d, err := scanDevice(row)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}

	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil || !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if d.Platform == "ios" {
		attachIOSStatus(r.Context(), d)
	}
	writeJSON(w, http.StatusOK, d)
}

// ── PUT /api/teacher/devices/{id} ────────────────────────────────────────────

type deviceUpdateRequest struct {
	Name             *string `json:"name"`
	DevPortalBlocked *bool   `json:"dev_portal_blocked"`
}

func HandleTeacherUpdateDevice(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}

	var body deviceUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// Ownership check first.
	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// Only a dev-role account may change dev-portal blocking.
	if body.DevPortalBlocked != nil && t.Role != "dev" {
		http.Error(w, "forbidden: only dev accounts can change dev portal access", http.StatusForbidden)
		return
	}
	if _, err := db.Pool.Exec(r.Context(),
		`UPDATE devices
		 SET    name                = COALESCE($1, name),
		        dev_portal_blocked  = COALESCE($2, dev_portal_blocked)
		 WHERE  id = $3`,
		body.Name, body.DevPortalBlocked, deviceID,
	); err != nil {
		slog.Error("update device: exec failed", "device_id", deviceID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	// If the dev portal is now blocked, revoke any active dev mode so monitoring
	// resumes immediately.
	if body.DevPortalBlocked != nil && *body.DevPortalBlocked {
		SetDevMode(deviceID, false)
	}

	row := db.Pool.QueryRow(r.Context(),
		`SELECT `+deviceCols+` FROM devices d WHERE d.id = $1`, deviceID)
	d, err := scanDevice(row)
	if err != nil {
		http.Error(w, "device not found after update", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// ── DELETE /api/teacher/devices/{id} ─────────────────────────────────────────

func HandleTeacherDeleteDevice(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}

	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var studentID uuid.UUID
	if err := db.Pool.QueryRow(r.Context(),
		"SELECT student_id FROM devices WHERE id = $1", deviceID,
	).Scan(&studentID); err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if err := markDeviceRemoved(r.Context(), deviceID, studentID, "teacher unenroll"); err != nil {
		slog.Error("unenroll device: removal transition failed", "device_id", deviceID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	actorID, actorRole := auditActor(t)
	auditDB := db.Pool
	go auditEventWithDB(
		context.Background(), auditDB,
		actorID.String(), actorRole, "device_remove", "device", deviceID.String(),
	)
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed", "id": deviceID.String()})
}

// ── POST /api/teacher/devices/{id}/purge ────────────────────────────────────

func HandleTeacherPurgeDevice(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}
	if t.Role != "dev" {
		http.Error(w, "forbidden: only dev accounts can purge devices", http.StatusForbidden)
		return
	}

	err = purgeRemovedDevice(r.Context(), deviceID)
	switch {
	case errors.Is(err, errDevicePurgeNotFound):
		http.Error(w, "device not found", http.StatusNotFound)
	case errors.Is(err, errDevicePurgeNotRemoved):
		http.Error(w, "only removed devices can be purged", http.StatusConflict)
	case err != nil:
		slog.Error("purge device failed", "device_id", deviceID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
	default:
		actorID, actorRole := auditActor(t)
		auditDB := db.Pool
		go auditEventWithDB(
			context.Background(), auditDB,
			actorID.String(), actorRole, "device_purge", "device", deviceID.String(),
		)
		deviceToStudentCache.Delete(deviceID)
		SetDevMode(deviceID, false)
		writeJSON(w, http.StatusOK, map[string]string{"purged": deviceID.String()})
	}
}

// ── POST /api/teacher/devices/{id}/lock ──────────────────────────────────────

type deviceLockRequest struct {
	DurationMins *int    `json:"duration_mins"`
	Message      *string `json:"message"`
	ImageURL     *string `json:"image_url"`
}

func HandleTeacherLockDevice(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}

	var body deviceLockRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid lock request", http.StatusBadRequest)
		return
	}

	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// Delivery availability does not prevent committing desired state.
	var udid, platform string
	var pushToken *string
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT udid, platform, push_token FROM devices WHERE id = $1`, deviceID,
	).Scan(&udid, &platform, &pushToken); err != nil {
		slog.Error("lock device: read device failed", "device_id", deviceID, "err", err)
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	lockedUntil := deviceLockUntil(platform, body.DurationMins, time.Now())

	var lockRevision int64
	var lockSource uuid.UUID
	var lockCommand uuid.UUID
	replayed := false
	acceptedCode := http.StatusOK
	if r.Header.Get("Idempotency-Key") != "" {
		acceptedCode = http.StatusAccepted
	}
	operationID, acceptErr := acceptDeviceOperation(r, deviceID, "lock", body, &acceptedCode, func(tx sqlExecutor) error {
		if err := tx.QueryRow(r.Context(), `UPDATE devices
		 SET locked_until = $1,
		     lock_message = $2,
		     lock_image_url = $3,
		     lock_revision = lock_revision + 1
		 WHERE id = $4
		 RETURNING lock_revision`,
			lockedUntil, body.Message, body.ImageURL, deviceID,
		).Scan(&lockRevision); err != nil {
			return err
		}
		if platform == "ios" {
			// Accept desired state and its existing MDM source atomically. A
			// crash before enqueue is recovered by the bounded MDM reconciler.
			nested := withDBPool(r.Context(), incidentTxDB{tx})
			nested = context.WithValue(nested, lockOperationRevisionKey{}, lockRevision)
			lockCommand = uuid.New()
			message := ""
			if body.Message != nil {
				message = *body.Message
			}
			_, err := insertQueuedCommandWithExecutor(nested, tx, deviceID, udid, lockCommand, replaceCommandUUID(DeviceLockCommandPlist(message, ""), lockCommand.String()), CommandPurposeDeviceLock, "")
			if err != nil {
				return err
			}
		}
		if r.Header.Get("Idempotency-Key") == "" {
			return nil
		}
		return tx.QueryRow(r.Context(), `SELECT lock_source_id FROM device_operations WHERE device_id=$1 AND lock_revision=$2`, deviceID, lockRevision).Scan(&lockSource)
	}, func() uuid.UUID { return lockSource }, func(tx sqlExecutor, source uuid.UUID) error {
		replayed = true
		return tx.QueryRow(r.Context(), `SELECT lock_revision FROM device_operations WHERE lock_source_id=$1 AND device_id=$2`, source, deviceID).Scan(&lockRevision)
	})
	if acceptErr != nil {
		code := http.StatusInternalServerError
		if errors.Is(acceptErr, errOperationIntentConflict) {
			code = http.StatusConflict
		}
		if errors.Is(acceptErr, errOperationKeyInvalid) {
			code = http.StatusBadRequest
		}
		http.Error(w, "device operation unavailable", code)
		return
	}

	actorID, actorRole := auditActor(t)
	auditDB := db.Pool
	if !replayed {
		go auditEventWithDB(
			context.Background(), auditDB,
			actorID.String(), actorRole, "device_lock", "device", deviceID.String(),
		)
	}

	commandCtx, cancelCommand := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancelCommand()
	deliveryStatus := "sent"
	responseStatus := http.StatusOK
	if !replayed && platform == "ios" {
		_ = dispatchTrackedReadCommand(commandCtx, lockCommand)
		deliveryStatus = "pending_reconciliation"
		responseStatus = http.StatusAccepted
	} else if !replayed {
		if err := sendDeviceLockCommand(
			commandCtx, deviceID, udid, platform, pushToken, lockedUntil,
			body.Message, body.ImageURL, lockRevision,
		); err != nil {
			slog.Error("lock device: command delivery failed", "device_id", deviceID, "err", err)
			deliveryStatus = "pending_reconciliation"
			responseStatus = http.StatusAccepted
		} else if platform == "ios" {
			// NanoMDM enqueue stores the command for the device's next check-in.
			// Delivery depends on APNs push (provisioned separately), so a success-
			// full enqueue is not yet a confirmed lock — report pending until the
			// device picks up the command.
			slog.Info("lock device: MDM enqueued, awaiting check-in", "device_id", deviceID)
			deliveryStatus = "pending_reconciliation"
			responseStatus = http.StatusAccepted
		}

	}
	row := db.Pool.QueryRow(r.Context(),
		`SELECT `+deviceCols+` FROM devices d WHERE d.id = $1`, deviceID)
	d, err := scanDevice(row)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if r.Header.Get("Idempotency-Key") != "" {
		responseStatus = acceptedCode
		deliveryStatus = "pending_reconciliation"
	}
	d.CommandDelivery = deliveryStatus
	writeJSONMeta(w, responseStatus, d, operationMetadata(operationID))
}

// ── POST /api/teacher/devices/{id}/unlock ────────────────────────────────────

func HandleTeacherUnlockDevice(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}

	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var platform string
	var pushToken *string
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT platform, push_token FROM devices WHERE id = $1`, deviceID,
	).Scan(&platform, &pushToken); err != nil {
		slog.Error("unlock device: read device failed", "device_id", deviceID, "err", err)
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}

	var lockRevision int64
	var lockSource uuid.UUID
	replayed := false
	acceptedCode := http.StatusOK
	if r.Header.Get("Idempotency-Key") != "" {
		acceptedCode = http.StatusAccepted
	}
	operationID, acceptErr := acceptDeviceOperation(r, deviceID, "lock", struct{ Unlock bool }{true}, &acceptedCode, func(tx sqlExecutor) error {
		if err := tx.QueryRow(r.Context(), `UPDATE devices
		 SET locked_until = NULL,
		     lock_message = NULL,
		     lock_image_url = NULL,
		     lock_revision = lock_revision + 1
		 WHERE id = $1
		 RETURNING lock_revision`,
			deviceID,
		).Scan(&lockRevision); err != nil {
			return err
		}
		if r.Header.Get("Idempotency-Key") == "" {
			return nil
		}
		return tx.QueryRow(r.Context(), `SELECT lock_source_id FROM device_operations WHERE device_id=$1 AND lock_revision=$2`, deviceID, lockRevision).Scan(&lockSource)
	}, func() uuid.UUID { return lockSource }, func(tx sqlExecutor, source uuid.UUID) error {
		replayed = true
		return tx.QueryRow(r.Context(), `SELECT lock_revision FROM device_operations WHERE lock_source_id=$1 AND device_id=$2`, source, deviceID).Scan(&lockRevision)
	})
	if acceptErr != nil {
		code := http.StatusInternalServerError
		if errors.Is(acceptErr, errOperationIntentConflict) {
			code = http.StatusConflict
		}
		if errors.Is(acceptErr, errOperationKeyInvalid) {
			code = http.StatusBadRequest
		}
		http.Error(w, "device operation unavailable", code)
		return
	}

	actorID, actorRole := auditActor(t)
	auditDB := db.Pool
	if !replayed {
		go auditEventWithDB(
			context.Background(), auditDB,
			actorID.String(), actorRole, "device_unlock", "device", deviceID.String(),
		)
	}

	deliveryStatus := "sent"
	responseStatus := http.StatusOK
	if !replayed && platform == "android" {
		commandCtx, cancelCommand := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancelCommand()
		if err := sendAndroidLockNudge(commandCtx, pushToken); err != nil {
			slog.Error("unlock device: command delivery failed", "device_id", deviceID, "err", err)
			deliveryStatus = "pending_reconciliation"
			responseStatus = http.StatusAccepted
		}
	}

	row := db.Pool.QueryRow(r.Context(),
		`SELECT `+deviceCols+` FROM devices d WHERE d.id = $1`, deviceID)
	d, err := scanDevice(row)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if r.Header.Get("Idempotency-Key") != "" {
		responseStatus = acceptedCode
		deliveryStatus = "pending_reconciliation"
	}
	d.CommandDelivery = deliveryStatus
	writeJSONMeta(w, responseStatus, d, operationMetadata(operationID))
}

// ── sendDeviceLockCommand ─────────────────────────────────────────────────────
// Extracted for testability: triggers the platform-specific lock command.
// For iOS it enqueues a NanoMDM DeviceLock. For Android it sends FCM.

type lockOperationRevisionKey struct{}

var sendAndroidCommand = fcm.SendCommand
var firebaseCommandReady = fcm.Ready

// enqueueIOSDeviceLock sends DeviceLock through the tracked command pipeline.
// NanoMDM stores the command and hands it to the device on its next check-in;
// command acknowledgements can therefore be correlated to the Vidi device.
func enqueueIOSDeviceLock(ctx context.Context, deviceID uuid.UUID, enrollmentID, lockMessage, phoneNumber string) error {
	if deviceID == uuid.Nil {
		return fmt.Errorf("enqueue MDM lock: device id is required")
	}
	if _, err := enqueueCommand(ctx, deviceID, enrollmentID,
		DeviceLockCommandPlist(lockMessage, phoneNumber), CommandPurposeDeviceLock, "",
	); err != nil {
		return fmt.Errorf("enqueue MDM lock: %w", err)
	}
	return nil
}

func sendDeviceLockCommand(
	ctx context.Context,
	deviceID uuid.UUID,
	udid, platform string,
	pushToken *string,
	lockedUntil time.Time,
	message, imageURL *string,
	revision int64,
) error {
	switch platform {
	case "ios":
		lockMessage := ""
		if message != nil {
			lockMessage = *message
		}
		return enqueueIOSDeviceLock(context.WithValue(ctx, lockOperationRevisionKey{}, revision), deviceID, udid, lockMessage, "")

	case "android":
		// Content-free nudge: FCM is not authenticated, so it never carries
		// lock state. The device triggers an immediate heartbeat and applies
		// the authoritative lock from the authenticated checkin response.
		return sendAndroidLockNudge(ctx, pushToken)
	}
	return nil
}

func sendAndroidLockNudge(ctx context.Context, pushToken *string) error {
	if pushToken == nil || *pushToken == "" {
		return fcm.ErrCommandTokenMissing
	}
	if !firebaseCommandReady() {
		return fcm.ErrMessagingUnavailable
	}
	return sendAndroidCommand(ctx, *pushToken, map[string]string{"action": "checkin"})
}
