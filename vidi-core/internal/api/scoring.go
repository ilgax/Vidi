package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"time"

	"vidi-core/internal/db"
	"vidi-core/internal/intel"

	"github.com/google/uuid"
)

var (
	expectedCountry = os.Getenv("EXPECTED_COUNTRY")
	alertThreshold  = 4
	fcmThreshold    = 6
)

type Alert struct {
	ID          uuid.UUID `json:"id"`
	DeviceID    uuid.UUID `json:"device_id"`
	Type        string    `json:"type"`
	Score       int       `json:"score"`
	TriggeredAt time.Time `json:"triggered_at"`
}

func ScoreCheckin(ctx context.Context, deviceID uuid.UUID, studentID uuid.UUID, ipInfo *intel.IPInfo) (int, error) {
	score := 0
	alertType := "vpn_suspected"

	// 1. ASN check
	if ipInfo != nil {
		if ipInfo.IPType == "datacenter" || ipInfo.IPType == "vpn" || ipInfo.IPType == "tor" {
			score += 3 // SCORE_DATACENTER_ASN
			if ipInfo.IPType == "vpn" || ipInfo.IsVPN {
				score += 3 // SCORE_VPN_PROVIDER
			}
		}

		// 2. Foreign residential
		if ipInfo.IPType == "residential" && ipInfo.Country != "" && expectedCountry != "" && ipInfo.Country != expectedCountry {
			score += 2 // SCORE_FOREIGN_RESIDENTIAL
		}

		// 3. Foreign country
		if ipInfo.Country != "" && expectedCountry != "" && ipInfo.Country != expectedCountry {
			score += 4 // SCORE_FOREIGN_COUNTRY
		}
	}

	// 4. DNS silence
	isInActive, err := isStudentInActiveHours(ctx, studentID)
	if err == nil && isInActive {
		isSilent, _ := isDeviceSilent(ctx, deviceID)
		if isSilent {
			score += 2 // SCORE_DNS_SILENCE
			alertType = "silent"
		}
	}

	// 5. Prior alert
	hasPrior, _ := hasUnresolvedAlert(ctx, deviceID)
	if hasPrior {
		score += 1 // SCORE_PRIOR_ALERT
	}

	if score < alertThreshold {
		return score, nil
	}

	// ── Fire Alert ─────────────────────────────────────────────────────────────
	alertID := uuid.New()
	now := time.Now()

	_, err = db.Pool.Exec(ctx,
		"INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged) VALUES ($1, $2, $3, $4, $5, false)",
		alertID, deviceID, alertType, score, now,
	)
	if err != nil {
		return score, err
	}

	// Update device status
	status := "active"
	if alertType == "vpn_suspected" {
		status = "vpn_suspected"
	} else if alertType == "silent" {
		status = "silent"
	}

	_, _ = db.Pool.Exec(ctx, "UPDATE devices SET status = $1 WHERE id = $2", status, deviceID)

	// Broadcast alert
	broadcastAlert(ctx, studentID, alertID, deviceID, alertType, score, now)

	return score, nil
}

func isStudentInActiveHours(ctx context.Context, studentID uuid.UUID) (bool, error) {
	// Query schedules for this student
	rows, err := db.Pool.Query(ctx, "SELECT days_of_week, start_time, end_time, timezone FROM schedules WHERE student_id = $1", studentID)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	// Implement schedule logic (simplified for now - assume True if no schedules)
	hasSchedules := false
	for rows.Next() {
		hasSchedules = true
		// Full time/timezone matching logic should go here
		// For v1 of migration, we can assume "In active hours" if any schedule matches the current day/time
	}
	if !hasSchedules {
		return true, nil
	}

	return true, nil // Placeholder
}

func isDeviceSilent(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var count int
	// We check for any log in the last 20 minutes (default grace)
	err := db.Pool.QueryRow(ctx,
		"SELECT count(*) FROM dns_logs WHERE device_id = $1 AND queried_at > now() - INTERVAL '20 minutes'",
		deviceID,
	).Scan(&count)
	return count == 0, err
}

func hasUnresolvedAlert(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var count int
	err := db.Pool.QueryRow(ctx,
		"SELECT count(*) FROM alerts WHERE device_id = $1 AND resolved_at IS NULL",
		deviceID,
	).Scan(&count)
	return count > 0, err
}

func broadcastAlert(ctx context.Context, studentID, alertID, deviceID uuid.UUID, alertType string, score int, now time.Time) {
	// 1. Find the teacher (created_by of the student)
	var teacherID uuid.UUID
	err := db.Pool.QueryRow(ctx, "SELECT created_by FROM users WHERE id = $1", studentID).Scan(&teacherID)
	if err != nil {
		slog.Error("broadcast: failed to find teacher", "student_id", studentID, "err", err)
		return
	}

	// 2. Build payload
	payload := map[string]interface{}{
		"type": "alert",
		"data": map[string]interface{}{
			"id":           alertID.String(),
			"device_id":    deviceID.String(),
			"type":         alertType,
			"score":        score,
			"triggered_at": now.Format(time.RFC3339),
			"acknowledged": false,
		},
	}

	// 3. Send to WebSocket Hub
	GlobalHub.Broadcast(teacherID.String(), mustMarshal(payload))

	// 4. Trigger FCM (forward to vidi-admin/Python for now)
	if score >= fcmThreshold {
		// TODO: Internal API call to Python to trigger FCM
	}
}

func mustMarshal(v interface{}) []byte {
	b, _ := json.Marshal(v)
	return b
}
