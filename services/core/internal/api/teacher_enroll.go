package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	errEnrollmentTokenNotFound         = errors.New("invalid enrollment token")
	errEnrollmentTokenUsed             = errors.New("enrollment token has already been used or expired")
	errEnrollmentDeviceConflict        = errors.New("device is already enrolled")
	errEnrollmentDeviceStudentConflict = errors.New("removed device belongs to another student")
)

type enrollRequest struct {
	Token     string  `json:"token"`
	UDID      string  `json:"udid"`
	Platform  string  `json:"platform"`
	Name      *string `json:"name"`
	Model     *string `json:"model"`
	OsVersion *string `json:"os_version"`
	PushToken *string `json:"push_token"`
}

// HandleEnroll is the Android / legacy enrollment endpoint.
// It validates a short-lived enrollment token, creates or reactivates the
// device row, marks the token as used, and returns a signed v1 HMAC device token.
// No authentication required — the enrollment token is the credential.
func HandleEnroll(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 4096)

	var body enrollRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if body.Token == "" || body.UDID == "" || body.Platform == "" {
		http.Error(w, "token, udid and platform are required", http.StatusBadRequest)
		return
	}

	if body.Platform != "android" {
		http.Error(w, "use the mobileconfig flow for iOS enrollment", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()
	// UDIDs are currently stored byte-for-byte. Keep that canonical value for
	// the advisory lock, lookup, reactivation guard, insert, and response.
	udid := body.UDID
	requestID := r.Header.Get("X-Request-ID")
	slog.Info("device enrollment attempt", "udid", udid, "request_id", requestID)

	var studentID uuid.UUID
	var deviceID uuid.UUID
	var reactivated bool
	// Fresh Media Activity enrollment instance for this enrollment attempt. It
	// rotates on reactivation even though the device UUID and signed token stay
	// the same, so telemetry can be bound to the exact enrollment that produced
	// it. It is an instance identifier, never a standalone credential.
	enrollmentGeneration := uuid.New()
	err := withDBTransaction(ctx, func(executor sqlExecutor) error {
		var tokenID uuid.UUID
		var preDeviceID *uuid.UUID
		var usedAt *time.Time
		var expiresAt time.Time

		// Transfer and student deletion take this gate before student/device and
		// token rows. Acquire it before the token to avoid a token/student lock
		// cycle with a concurrently committing ownership change.
		if _, err := executor.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended(student_id::text, 0))
			 FROM enrollment_tokens WHERE token = $1`, body.Token,
		); err != nil {
			return fmt.Errorf("lock enrollment student: %w", err)
		}
		// Waiting for ownership must not let a token expired by the transfer
		// remain valid against the earlier request-start timestamp.
		now = time.Now().UTC()

		// Lock the token before checking its state. This keeps token validation,
		// device replacement, and token consumption in the same transaction.
		if err := executor.QueryRow(ctx,
			`SELECT id, student_id, used_at, expires_at, pre_device_id
			 FROM enrollment_tokens WHERE token = $1
			   AND (target_platform = 'android' OR target_platform IS NULL)
			   AND EXISTS (
				 SELECT 1 FROM users
				 WHERE users.id = enrollment_tokens.student_id
				   AND users.role = 'student'
				   AND users.is_active = TRUE
			   )
			 FOR UPDATE`, body.Token,
		).Scan(&tokenID, &studentID, &usedAt, &expiresAt, &preDeviceID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errEnrollmentTokenNotFound
			}
			return fmt.Errorf("lock enrollment token: %w", err)
		}
		if usedAt != nil || !expiresAt.After(now) {
			return errEnrollmentTokenUsed
		}

		// The token lock alone does not serialize different tokens targeting the
		// same UDID. A transaction-scoped advisory lock closes that race.
		if _, err := executor.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, udid,
		); err != nil {
			return fmt.Errorf("lock enrollment UDID: %w", err)
		}

		var existingDeviceID, existingStudentID uuid.UUID
		var existingRemovedAt *time.Time
		existingErr := executor.QueryRow(ctx,
			`SELECT id, student_id, removed_at
			 FROM devices
			 WHERE udid = $1
			 FOR UPDATE`, udid,
		).Scan(&existingDeviceID, &existingStudentID, &existingRemovedAt)
		switch {
		case existingErr == nil:
			slog.Info("device enrollment found existing device", "udid", udid, "device_id", existingDeviceID, "removed_at", existingRemovedAt, "request_id", requestID)
			if existingRemovedAt == nil {
				return errEnrollmentDeviceConflict
			}
			if existingStudentID != studentID {
				return errEnrollmentDeviceStudentConflict
			}

			// Re-enrollment is a lifecycle reactivation, not a deletion and
			// replacement. Keep the device UUID and every child/history row, but
			// clear current-install state so the new installation starts clean.
			updated, err := executor.Exec(ctx,
				`UPDATE devices
				 SET platform = $1,
				     name = $2,
				     model = $3,
				     os_version = $4,
				     push_token = $5,
				     removed_at = NULL,
				     status = 'active',
				     enrolled_at = $6,
				     last_checkin = NULL,
				     last_ip = NULL,
				     last_asn = NULL,
				     last_ip_type = NULL,
				     last_management_checkin = NULL,
				     last_dns_at = NULL,
				     dns_monitoring_resumed_at = NULL,
				     protection_health = NULL,
				     protection_health_reported_at = NULL,
				     integrity_state = NULL,
				     integrity_verdict_json = NULL,
				     integrity_last_attempted_at = NULL,
				     integrity_last_success_at = NULL,
				     integrity_last_error_category = NULL,
				     integrity_last_error_message = NULL,
				     management_ready_at = NULL,
				     locked_until = NULL,
				     lock_message = NULL,
				     lock_image_url = NULL,
				     lock_revision = lock_revision + 1,
				     media_enrollment_generation = $10
				 WHERE id = $7
				   AND student_id = $8
				   AND udid = $9
				   AND removed_at IS NOT NULL`,
				body.Platform, body.Name, body.Model, body.OsVersion, body.PushToken,
				now, existingDeviceID, studentID, udid, enrollmentGeneration,
			)
			if err != nil {
				return fmt.Errorf("reactivate retired device: %w", err)
			}
			if updated.RowsAffected() != 1 {
				return errEnrollmentDeviceConflict
			}

			deviceID = existingDeviceID
			reactivated = true
		case errors.Is(existingErr, pgx.ErrNoRows):
			// Normal enrollment: there is no existing device for this UDID.
		default:
			return fmt.Errorf("find device for enrollment: %w", existingErr)
		}

		if !reactivated {
			deviceID = uuid.New()
			if preDeviceID != nil {
				deviceID = *preDeviceID
			}
			if err := executor.QueryRow(ctx,
				`INSERT INTO devices (id, student_id, udid, platform, name, model, os_version, push_token, media_enrollment_generation)
				 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
				 RETURNING id`,
				deviceID, studentID, udid, body.Platform, body.Name, body.Model, body.OsVersion, body.PushToken, enrollmentGeneration,
			).Scan(&deviceID); err != nil {
				return fmt.Errorf("create enrollment device: %w", err)
			}
		}

		var consumedStudentID uuid.UUID
		if err := executor.QueryRow(ctx,
			`UPDATE enrollment_tokens
			 SET used_at = $1, device_id = $2
			 WHERE id = $3
			   AND used_at IS NULL
			   AND expires_at > $1
			   AND EXISTS (
				 SELECT 1 FROM users
				 WHERE users.id = enrollment_tokens.student_id
				   AND users.role = 'student'
				   AND users.is_active = TRUE
			   )
			 RETURNING student_id`,
			now, deviceID, tokenID,
		).Scan(&consumedStudentID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errEnrollmentTokenUsed
			}
			return fmt.Errorf("consume enrollment token: %w", err)
		}
		if consumedStudentID != studentID {
			return fmt.Errorf("consume enrollment token: student changed")
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errEnrollmentTokenNotFound) {
			http.Error(w, errEnrollmentTokenNotFound.Error(), http.StatusNotFound)
			return
		}
		if errors.Is(err, errEnrollmentTokenUsed) {
			http.Error(w, errEnrollmentTokenUsed.Error(), http.StatusConflict)
			return
		}
		if errors.Is(err, errEnrollmentDeviceConflict) {
			slog.Info("device enrollment rejected existing device", "udid", udid, "request_id", requestID)
			http.Error(w, errEnrollmentDeviceConflict.Error(), http.StatusConflict)
			return
		}
		if errors.Is(err, errEnrollmentDeviceStudentConflict) {
			slog.Info("device enrollment rejected cross-student retired device", "udid", udid, "student_id", studentID, "request_id", requestID)
			http.Error(w, errEnrollmentDeviceStudentConflict.Error(), http.StatusConflict)
			return
		}
		slog.Error("device enrollment transaction failed", "udid", udid, "request_id", requestID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if reactivated {
		deviceToStudentCache.Delete(deviceID)
		SetDevMode(deviceID, false)
	}
	slog.Info("device enrollment transaction committed", "udid", udid, "student_id", studentID, "device_id", deviceID, "request_id", requestID)

	// Build the signed v1 HMAC token after the database transaction commits.
	signedToken := security.GenerateDeviceToken(deviceID.String(), jwtSecret())

	slog.Info("device enrolled", "udid", udid, "student_id", studentID, "device_id", deviceID, "request_id", requestID)

	// Return the device record with the signed token as its ID.
	resp := deviceResponse{
		ID:               signedToken,
		StudentID:        studentID.String(),
		UDID:             udid,
		Platform:         body.Platform,
		Name:             body.Name,
		Model:            body.Model,
		OsVersion:        body.OsVersion,
		PushToken:        nil,
		Status:           "enrolled",
		EnrollmentStatus: "enrolled",
		EnrolledAt:       now,
		GracePeriodMins:  20,
		// Media Activity binds uploads to this exact enrollment instance.
		EnrollmentGeneration: enrollmentGeneration.String(),
	}
	writeJSON(w, http.StatusCreated, resp)
}
