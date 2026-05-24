package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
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

	// 1. Fetch enrollment token.
	var studentID uuid.UUID
	var usedAt *time.Time
	var expiresAt time.Time
	var preDeviceID *uuid.UUID

	if err := db.Pool.QueryRow(ctx,
		`SELECT student_id, used_at, expires_at, pre_device_id
		 FROM   enrollment_tokens
		 WHERE  token = $1`,
		body.Token,
	).Scan(&studentID, &usedAt, &expiresAt, &preDeviceID); err != nil {
		http.Error(w, "invalid enrollment token", http.StatusNotFound)
		return
	}

	// 2. Token must not have been used.
	if usedAt != nil {
		http.Error(w, "enrollment token has already been used", http.StatusConflict)
		return
	}

	// 3. Token must not be expired.
	if expiresAt.Before(now) {
		http.Error(w, "enrollment token has expired", http.StatusGone)
		return
	}

	// 4. UDID must not already be enrolled.
	var udidExists bool
	if err := db.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM devices WHERE udid = $1)`, body.UDID,
	).Scan(&udidExists); err != nil {
		slog.Error("enroll: udid check failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if udidExists {
		http.Error(w, "device with this UDID is already enrolled", http.StatusConflict)
		return
	}

	// 5. Determine device ID.
	deviceID := uuid.New()
	if preDeviceID != nil {
		deviceID = *preDeviceID
	}

	// 6. Insert the device.
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO devices
		         (id, student_id, udid, platform, name, model, os_version, push_token)
		 VALUES  ($1, $2, $3, $4, $5, $6, $7, $8)`,
		deviceID, studentID, body.UDID, body.Platform,
		body.Name, body.Model, body.OsVersion, body.PushToken,
	); err != nil {
		slog.Error("enroll: insert device failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	// 7. Mark token as used.
	if _, err := db.Pool.Exec(ctx,
		`UPDATE enrollment_tokens
		 SET    used_at   = $1,
		        device_id = $2
		 WHERE  token = $3`,
		now, deviceID, body.Token,
	); err != nil {
		slog.Error("enroll: mark token used failed", "device_id", deviceID, "err", err)
		// Non-fatal: device is already created. Log and continue.
	}

	// 8. Build signed v1 HMAC token (same algorithm as Python: v1.<uuid>.<sha256>).
	signedToken := security.GenerateDeviceToken(deviceID.String(), jwtSecret())

	slog.Info("device enrolled", "udid", body.UDID, "student_id", studentID, "device_id", deviceID)

	// Return the device record with the signed token as its ID.
	resp := deviceResponse{
		ID:              signedToken,
		StudentID:       studentID.String(),
		UDID:            body.UDID,
		Platform:        body.Platform,
		Name:            body.Name,
		Model:           body.Model,
		OsVersion:       body.OsVersion,
		PushToken:       body.PushToken,
		Status:          "active",
		EnrolledAt:      now,
		GracePeriodMins: 20,
	}
	writeJSON(w, http.StatusCreated, resp)
}
