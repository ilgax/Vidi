package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"time"

	"vidi-core/internal/db"
	"vidi-core/internal/intel"

	"github.com/google/uuid"
)

var (
	expectedCountry = os.Getenv("EXPECTED_COUNTRY")
	alertThreshold  = envInt("ALERT_THRESHOLD", 4)
	fcmThreshold    = envInt("FCM_THRESHOLD", 6)

	scoreDatacenter     = envInt("SCORE_DATACENTER_ASN", 3)
	scoreVpnProvider    = envInt("SCORE_VPN_PROVIDER", 3)
	scoreForeignCountry = envInt("SCORE_FOREIGN_COUNTRY", 4)
	scoreForeignRes     = envInt("SCORE_FOREIGN_RESIDENTIAL", 2)
	scoreDnsSilence     = envInt("SCORE_DNS_SILENCE", 2)
	scorePriorAlert     = envInt("SCORE_PRIOR_ALERT", 1)
)

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		var i int
		if _, err := fmt.Sscanf(v, "%d", &i); err == nil {
			return i
		}
	}
	return def
}

func ScoreCheckin(ctx context.Context, deviceID uuid.UUID, studentID uuid.UUID, ipInfo *intel.IPInfo) (int, error) {
	// Skip all scoring if maintenance mode is ON
	if on, _ := isMaintenanceMode(ctx); on {
		return 0, nil
	}

	score := 0
	alertType := "vpn_suspected"

	// 1. ASN check
	if ipInfo != nil {
		if ipInfo.IPType == "datacenter" || ipInfo.IPType == "vpn" || ipInfo.IPType == "tor" {
			score += scoreDatacenter
			if ipInfo.IPType == "vpn" || ipInfo.IsVPN {
				score += scoreVpnProvider
			}
		}

		// 2. Foreign residential
		if ipInfo.IPType == "residential" && ipInfo.Country != "" && expectedCountry != "" && ipInfo.Country != expectedCountry {
			score += scoreForeignRes
		}

		// 3. Foreign country
		if ipInfo.Country != "" && expectedCountry != "" && ipInfo.Country != expectedCountry {
			score += scoreForeignCountry
			alertType = "vpn_suspected"
		}
	}

	// 4. DNS silence
	isInActive, err := isStudentInActiveHours(ctx, studentID)
	if err == nil && isInActive {
		isSilent, _ := isDeviceSilent(ctx, deviceID)
		if isSilent {
			score += scoreDnsSilence
			alertType = "silent"
		}
	}

	// 5. Prior alert
	hasPrior, _ := hasUnresolvedAlert(ctx, deviceID)
	if hasPrior {
		score += scorePriorAlert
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

	now := time.Now()
	hasSchedules := false

	for rows.Next() {
		hasSchedules = true
		var days []int32
		var startTime, endTime time.Time // pgx maps Time to time.Time (base date 0001-01-01)
		var tzStr string

		if err := rows.Scan(&days, &startTime, &endTime, &tzStr); err != nil {
			continue
		}

		// Load timezone
		loc, err := time.LoadLocation(tzStr)
		if err != nil {
			loc = time.UTC
		}

		// Get local time for student
		localNow := now.In(loc)

		// 0=Sun ... 6=Sat (matching our Python/Dashboard convention)
		dow := int(localNow.Weekday())

		// Check day
		dayMatch := false
		for _, d := range days {
			if int(d) == dow {
				dayMatch = true
				break
			}
		}
		if !dayMatch {
			continue
		}

		// Check time
		// We only care about the Clock part (Hour/Min/Sec)
		currHour, currMin, currSec := localNow.Clock()
		currSeconds := currHour*3600 + currMin*60 + currSec

		startHour, startMin, startSec := startTime.Clock()
		startSeconds := startHour*3600 + startMin*60 + startSec

		endHour, endMin, endSec := endTime.Clock()
		endSeconds := endHour*3600 + endMin*60 + endSec

		if currSeconds >= startSeconds && currSeconds <= endSeconds {
			return true, nil
		}
	}

	if !hasSchedules {
		// No schedule means always monitored
		return true, nil
	}

	return false, nil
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

func isMaintenanceMode(ctx context.Context) (bool, error) {
	var val string
	err := db.Pool.QueryRow(ctx, "SELECT value FROM system_settings WHERE key = 'maintenance_mode'").Scan(&val)
	if err != nil {
		return false, err
	}
	return val == "true", nil
}
