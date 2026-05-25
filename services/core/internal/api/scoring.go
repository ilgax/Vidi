package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"core/internal/db"
	"core/internal/fcm"
	"core/internal/intel"

	"github.com/google/uuid"
)

// devModeDevices is an in-memory set of device IDs that have toggled dev mode
// on from the Dev Portal. Entries are lost on restart (intentional — no persistence).
var devModeDevices sync.Map

// SetDevMode adds or removes a device from the dev mode set.
func SetDevMode(deviceID uuid.UUID, enabled bool) {
	if enabled {
		devModeDevices.Store(deviceID, true)
	} else {
		devModeDevices.Delete(deviceID)
	}
}

// IsDevMode returns true if the device has dev mode active.
func IsDevMode(deviceID uuid.UUID) bool {
	_, ok := devModeDevices.Load(deviceID)
	return ok
}

var (
	expectedCountry = os.Getenv("EXPECTED_COUNTRY")
	alertThreshold  = envInt("ALERT_THRESHOLD", 4)
	fcmThreshold    = envInt("FCM_THRESHOLD", 6)

	scoreDatacenter     = envInt("SCORE_DATACENTER_ASN", 3)
	scoreVpnProvider    = envInt("SCORE_VPN_PROVIDER", 3)
	scoreForeignCountry = envInt("SCORE_FOREIGN_COUNTRY", 4)
	scoreForeignRes     = envInt("SCORE_FOREIGN_RESIDENTIAL", 2)
	scoreDnsSilence     = envInt("SCORE_DNS_SILENCE", 3)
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
	// Skip all scoring if dev mode is active for this device.
	if IsDevMode(deviceID) {
		slog.Debug("scoring: dev mode active, skipping", "device_id", deviceID)
		return 0, nil
	}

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

	// 4. DNS silence — use per-device grace_period_mins from DB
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

	// Idempotency guard: if there is already an active unresolved alert for
	// this device, do not insert a duplicate. The existing alert already
	// notified the teacher and will stay visible until resolved.
	if hasPrior {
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
	var status string
	if alertType == "vpn_suspected" {
		status = "vpn_suspected"
	} else {
		status = "silent"
	}

	if _, err := db.Pool.Exec(ctx, "UPDATE devices SET status = $1 WHERE id = $2", status, deviceID); err != nil {
		slog.Error("scoring: status update failed after alert", "device_id", deviceID, "status", status, "err", err)
	}

	// Broadcast alert
	BroadcastAlert(ctx, studentID, alertID, deviceID, alertType, score, now)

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
	var graceMins int
	err := db.Pool.QueryRow(ctx,
		"SELECT grace_period_mins FROM devices WHERE id = $1", deviceID,
	).Scan(&graceMins)
	if err != nil || graceMins == 0 {
		graceMins = silenceGracePeriod
	}

	// Use EXISTS instead of COUNT(*) to short-circuit on first matching row.
	var hasDnsActivity bool
	err = db.Pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM dns_logs WHERE device_id = $1 AND queried_at > now() - INTERVAL '1 minute' * $2)",
		deviceID, graceMins,
	).Scan(&hasDnsActivity)
	return !hasDnsActivity, err
}

func hasUnresolvedAlert(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var count int
	err := db.Pool.QueryRow(ctx,
		"SELECT count(*) FROM alerts WHERE device_id = $1 AND resolved_at IS NULL",
		deviceID,
	).Scan(&count)
	return count > 0, err
}

func BroadcastAlert(ctx context.Context, studentID, alertID, deviceID uuid.UUID, alertType string, score int, now time.Time) {
	// 1. Find the teacher (created_by of the student)
	var teacherID uuid.UUID
	var teacherFcmToken *string
	err := db.Pool.QueryRow(ctx,
		"SELECT u.id, u.fcm_token FROM users u WHERE u.id = (SELECT created_by FROM users WHERE id = $1)",
		studentID,
	).Scan(&teacherID, &teacherFcmToken)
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
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(payload))

	// 4. Trigger FCM push for high-score alerts
	if score >= fcmThreshold && teacherFcmToken != nil && *teacherFcmToken != "" {
		alertNames := map[string]string{
			"vpn_suspected": "VPN Şüphesi",
			"silent":        "Sessizlik",
			"removed":       "Kaldırıldı",
		}
		alertName := alertType
		if n, ok := alertNames[alertType]; ok {
			alertName = n
		}

		var deviceName string
		_ = db.Pool.QueryRow(ctx,
			"SELECT COALESCE(name, '') FROM devices WHERE id = $1", deviceID,
		).Scan(&deviceName)
		if deviceName == "" {
			deviceName = deviceID.String()
		}

		SafeGo(func() {
			fcm.SendPush(context.Background(),
				*teacherFcmToken,
				"Sayaç Kaç Net — Yüksek Risk Uyarısı",
				fmt.Sprintf("%s isimli cihaz %d puan aldı (%s)", deviceName, score, alertName),
			)
		})
	}
}

func MustMarshal(v interface{}) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		slog.Error("mustmarshal: json encode failed", "err", err)
		return []byte("{}")
	}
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

var heartbeatTimeout = envInt("HEARTBEAT_TIMEOUT_MINUTES", 30)
var silenceGracePeriod = envInt("SILENCE_GRACE_PERIOD", 20)

func CheckRemoval(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var lastCheckin time.Time
	var studentID uuid.UUID
	var gracePeriodMins int
	var status string

	err := db.Pool.QueryRow(ctx,
		"SELECT last_checkin, student_id, grace_period_mins, status FROM devices WHERE id = $1",
		deviceID,
	).Scan(&lastCheckin, &studentID, &gracePeriodMins, &status)
	if err != nil {
		return false, err
	}

	if gracePeriodMins == 0 {
		gracePeriodMins = heartbeatTimeout
	}

	if status == "removed" {
		return false, nil
	}

	if time.Since(lastCheckin) <= time.Duration(gracePeriodMins)*time.Minute {
		return false, nil
	}

	if _, err := db.Pool.Exec(ctx,
		"UPDATE devices SET status = 'removed' WHERE id = $1", deviceID,
	); err != nil {
		slog.Error("check_removal: status update failed", "device_id", deviceID, "err", err)
	}

	alertID := uuid.New()
	now := time.Now()
	if _, err := db.Pool.Exec(ctx,
		"INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged) VALUES ($1, $2, 'removed', 4, $3, false)",
		alertID, deviceID, now,
	); err != nil {
		slog.Error("check_removal: alert insert failed", "device_id", deviceID, "err", err)
	}

	slog.Info("device marked removed", "device_id", deviceID)

	BroadcastAlert(ctx, studentID, alertID, deviceID, "removed", 4, now)

	return true, nil
}
