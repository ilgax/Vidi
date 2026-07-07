package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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

	// 1. Atomically claim the token, validate it, insert the device, and mark
	//    it used in a single CTE so concurrent enroll attempts cannot both
	//    succeed (no TOCTOU window between SELECT and UPDATE).
	var studentID uuid.UUID
	var deviceID uuid.UUID
	err := db.Pool.QueryRow(ctx,
		`WITH eligible AS (
		    SELECT id, student_id, pre_device_id
		    FROM enrollment_tokens
		    WHERE token = $1
		      AND used_at IS NULL
		      AND expires_at > $4
		    FOR UPDATE
		), ensured AS (
		    INSERT INTO devices (id, student_id, udid, platform, name, model, os_version, push_token)
		    SELECT COALESCE(pre_device_id, $2), student_id, $3, $5, $6, $7, $8, $9
		    FROM eligible
		    RETURNING id, student_id
		), consumed AS (
		    UPDATE enrollment_tokens AS token
		    SET used_at = $4, device_id = ensured.id
		    FROM eligible
		    JOIN ensured ON ensured.id = COALESCE(eligible.pre_device_id, $2)
		    WHERE token.id = eligible.id
		    RETURNING eligible.student_id, ensured.id
		)
		SELECT student_id, id FROM consumed`,
		body.Token, uuid.New(), body.UDID, now,
		body.Platform, body.Name, body.Model, body.OsVersion, body.PushToken,
	).Scan(&studentID, &deviceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Distinguish expired/used vs not-found for a clearer client error.
			var exists bool
			if qErr := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM enrollment_tokens WHERE token = $1)`, body.Token).Scan(&exists); qErr != nil {
				slog.Error("enroll: token existence check failed", "err", qErr)
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			if exists {
				http.Error(w, "enrollment token has already been used or expired", http.StatusConflict)
			} else {
				http.Error(w, "invalid enrollment token", http.StatusNotFound)
			}
			return
		}
		// UDID conflict surfaces as a unique-violation here.
		if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique constraint") {
			http.Error(w, "device with this UDID is already enrolled", http.StatusConflict)
			return
		}
		slog.Error("enroll: atomic consume failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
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
		PushToken:       nil,
		Status:          "active",
		EnrolledAt:      now,
		GracePeriodMins: 20,
	}
	writeJSON(w, http.StatusCreated, resp)
}
