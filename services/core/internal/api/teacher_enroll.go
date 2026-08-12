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
	errEnrollmentTokenNotFound  = errors.New("invalid enrollment token")
	errEnrollmentTokenUsed      = errors.New("enrollment token has already been used or expired")
	errEnrollmentDeviceConflict = errors.New("device is already enrolled")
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
// It validates a short-lived enrollment token, creates the device row,
// marks the token as used, and returns a signed v1 HMAC device token.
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

	ctx := r.Context()
	now := time.Now().UTC()
	// UDIDs are currently stored byte-for-byte. Keep that canonical value for
	// the advisory lock, lookup, delete guard, insert, and response.
	udid := body.UDID
	requestID := r.Header.Get("X-Request-ID")
	slog.Info("device enrollment attempt", "udid", udid, "request_id", requestID)

	var studentID uuid.UUID
	var deviceID uuid.UUID
	var replacedDeviceID *uuid.UUID
	err := withDBTransaction(ctx, func(executor sqlExecutor) error {
		var tokenID uuid.UUID
		var preDeviceID *uuid.UUID
		var usedAt *time.Time
		var expiresAt time.Time

		// Lock the token before checking its state. This keeps token validation,
		// device replacement, and token consumption in the same transaction.
		if err := executor.QueryRow(ctx,
			`SELECT id, student_id, used_at, expires_at, pre_device_id
			 FROM enrollment_tokens
			 WHERE token = $1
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

		var existingDeviceID uuid.UUID
		var existingStatus string
		existingErr := executor.QueryRow(ctx,
			`SELECT id, status
			 FROM devices
			 WHERE udid = $1
			 FOR UPDATE`, udid,
		).Scan(&existingDeviceID, &existingStatus)
		switch {
		case existingErr == nil:
			slog.Info("device enrollment found existing device", "udid", udid, "device_id", existingDeviceID, "status", existingStatus, "request_id", requestID)
			if existingStatus != "removed" {
				return errEnrollmentDeviceConflict
			}

			// The state and identity predicates ensure that only the retired row
			// selected above can be replaced. Device child rows use the schema's
			// intentional CASCADE behavior and are removed in this transaction.
			deleted, err := executor.Exec(ctx,
				`WITH del_dns_log_receipts AS (
					DELETE FROM dns_log_receipts WHERE device_id = $1
				)
				DELETE FROM devices
				 WHERE id = $1
				   AND udid = $2
				   AND status = 'removed'`, existingDeviceID, udid,
			)
			if err != nil {
				return fmt.Errorf("delete retired device: %w", err)
			}
			if deleted.RowsAffected() != 1 {
				return errEnrollmentDeviceConflict
			}
			retiredID := existingDeviceID
			replacedDeviceID = &retiredID
			slog.Info("device enrollment deleted retired device", "udid", udid, "device_id", existingDeviceID, "request_id", requestID)
		case errors.Is(existingErr, pgx.ErrNoRows):
			// Normal enrollment: there is no existing device for this UDID.
		default:
			return fmt.Errorf("find device for enrollment: %w", existingErr)
		}

		deviceID = uuid.New()
		if preDeviceID != nil {
			deviceID = *preDeviceID
		}
		if err := executor.QueryRow(ctx,
			`INSERT INTO devices (id, student_id, udid, platform, name, model, os_version, push_token)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			 RETURNING id`,
			deviceID, studentID, udid, body.Platform, body.Name, body.Model, body.OsVersion, body.PushToken,
		).Scan(&deviceID); err != nil {
			return fmt.Errorf("create enrollment device: %w", err)
		}

		var consumedStudentID uuid.UUID
		if err := executor.QueryRow(ctx,
			`UPDATE enrollment_tokens
			 SET used_at = $1, device_id = $2
			 WHERE id = $3
			   AND used_at IS NULL
			   AND expires_at > $1
			 RETURNING student_id`,
			now, deviceID, tokenID,
		).Scan(&consumedStudentID); err != nil {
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
		slog.Error("device enrollment transaction failed", "udid", udid, "request_id", requestID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if replacedDeviceID != nil {
		deviceToStudentCache.Delete(*replacedDeviceID)
		SetDevMode(*replacedDeviceID, false)
	}
	slog.Info("device enrollment transaction committed", "udid", udid, "student_id", studentID, "device_id", deviceID, "request_id", requestID)

	// Build the signed v1 HMAC token after the database transaction commits.
	signedToken := security.GenerateDeviceToken(deviceID.String(), jwtSecret())

	slog.Info("device enrolled", "udid", udid, "student_id", studentID, "device_id", deviceID, "request_id", requestID)

	// Return the device record with the signed token as its ID.
	resp := deviceResponse{
		ID:              signedToken,
		StudentID:       studentID.String(),
		UDID:            udid,
		Platform:        body.Platform,
		Name:            body.Name,
		Model:           body.Model,
		OsVersion:       body.OsVersion,
		PushToken:       nil,
		Status:          "active",
		EnrolledAt:      now,
		GracePeriodMins: 20,
	}
	writeJSON(w, http.StatusCreated, resp)
}
