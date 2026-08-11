package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"core/internal/fcm"
	"core/internal/intel"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	scoreDnsSilence     = envInt("SCORE_DNS_SILENCE", 4)
	scorePriorAlert     = envInt("SCORE_PRIOR_ALERT", 1)
)

const insertAlertSQL = `WITH device_lock AS (
    SELECT pg_advisory_xact_lock(hashtextextended($2::uuid::text, 0))
)
INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged)
SELECT $1::uuid, $2::uuid, $3, $4, $5, false
FROM device_lock
WHERE NOT EXISTS (
    SELECT 1 FROM alerts
    WHERE device_id = $2::uuid
      AND resolved_at IS NULL
      AND type IN ('vpn_suspected', 'silent', 'removed')
)
RETURNING id`

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		var i int
		if _, err := fmt.Sscanf(v, "%d", &i); err == nil {
			return i
		}
	}
	return def
}

func ScoreCheckin(ctx context.Context, deviceID uuid.UUID, studentID uuid.UUID, ipInfo *intel.IPInfo, graceMins *int) (int, error) {
	// Skip all scoring if dev mode is active for this device.
	if IsDevMode(deviceID) {
		slog.Debug("scoring: dev mode active, skipping", "device_id", deviceID)
		return 0, nil
	}

	// Skip all scoring if maintenance mode is ON
	if on, _ := IsMaintenanceMode(ctx); on {
		return 0, nil
	}

	score := 0
	alertType := "vpn_suspected"

	// 1. ASN check
	if ipInfo != nil {
		networkScore := score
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
		if score == networkScore {
			recoverVPNDevice(ctx, deviceID, studentID)
		}
	}

	// 4. DNS silence — use per-device grace_period_mins from DB
	isInActive, err := isStudentInActiveHours(ctx, studentID)
	if err == nil && isInActive {
		isSilent, silenceErr := isDeviceSilent(ctx, deviceID, graceMins)
		if isSilent {
			score += scoreDnsSilence
			alertType = "silent"
		} else if silenceErr == nil {
			recoverSilentDevice(ctx, deviceID, studentID)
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

	err = dbForContext(ctx).QueryRow(ctx,
		insertAlertSQL,
		alertID, deviceID, alertType, score, now,
	).Scan(&alertID)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return score, nil
		}
		return score, err
	}

	// Update device status
	var status string
	if alertType == "vpn_suspected" {
		status = "vpn_suspected"
	} else {
		status = "silent"
	}

	if _, err := dbForContext(ctx).Exec(ctx, "UPDATE devices SET status = $1 WHERE id = $2", status, deviceID); err != nil {
		slog.Error("scoring: status update failed after alert", "device_id", deviceID, "status", status, "err", err)
	}

	// Broadcast alert
	BroadcastAlert(ctx, studentID, alertID, deviceID, alertType, score, now)

	return score, nil
}

// recoverVPNDevice clears a derived VPN state only after IP intelligence has
// confirmed that the current address adds no network-risk score.
func recoverVPNDevice(ctx context.Context, deviceID, studentID uuid.UUID) {
	if _, err := dbForContext(ctx).Exec(ctx,
		"UPDATE devices SET status = 'active' WHERE id = $1 AND status = 'vpn_suspected'", deviceID,
	); err != nil {
		slog.Error("scoring: recover VPN device status failed", "device_id", deviceID, "err", err)
		return
	}

	var alertID uuid.UUID
	now := time.Now()
	err := dbForContext(ctx).QueryRow(ctx,
		`UPDATE alerts SET resolved_at = $2
		 WHERE device_id = $1 AND type = 'vpn_suspected' AND resolved_at IS NULL
		 RETURNING id`, deviceID, now,
	).Scan(&alertID)
	if err == nil {
		broadcastAlertResolved(ctx, studentID, deviceID, alertID, now)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		slog.Error("scoring: resolve VPN alert failed", "device_id", deviceID, "err", err)
	}
}

// recoverSilentDevice clears the derived silent state as soon as DNS activity
// returns, allowing a later silence period to create a new alert.
func recoverSilentDevice(ctx context.Context, deviceID, studentID uuid.UUID) {
	if _, err := dbForContext(ctx).Exec(ctx,
		"UPDATE devices SET status = 'active' WHERE id = $1 AND status = 'silent'", deviceID,
	); err != nil {
		slog.Error("scoring: recover silent device status failed", "device_id", deviceID, "err", err)
		return
	}

	var alertID uuid.UUID
	now := time.Now()
	err := dbForContext(ctx).QueryRow(ctx,
		`UPDATE alerts SET resolved_at = $2
		 WHERE device_id = $1 AND type = 'silent' AND resolved_at IS NULL
		 RETURNING id`, deviceID, now,
	).Scan(&alertID)
	if err == nil {
		broadcastAlertResolved(ctx, studentID, deviceID, alertID, now)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		slog.Error("scoring: resolve silent alert failed", "device_id", deviceID, "err", err)
	}
}

func isStudentInActiveHours(ctx context.Context, studentID uuid.UUID) (bool, error) {
	// Query schedules for this student
	rows, err := dbForContext(ctx).Query(ctx, "SELECT days_of_week, start_time, end_time, timezone FROM schedules WHERE student_id = $1", studentID)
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

		if scheduleActiveAt(localNow, days, startTime, endTime) {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}

	if !hasSchedules {
		// No schedule means always monitored
		return true, nil
	}

	return false, nil
}

func scheduleActiveAt(localNow time.Time, days []int32, startTime, endTime time.Time) bool {
	currSeconds := clockSeconds(localNow)
	startSeconds := clockSeconds(startTime)
	endSeconds := clockSeconds(endTime)

	if startSeconds <= endSeconds {
		return scheduleIncludesDay(days, localNow.Weekday()) &&
			currSeconds >= startSeconds && currSeconds <= endSeconds
	}

	// For a schedule such as Monday 22:00–02:00, the late-night segment
	// belongs to Monday and the after-midnight segment belongs to the schedule
	// that started on the previous local calendar day.
	if currSeconds >= startSeconds {
		return scheduleIncludesDay(days, localNow.Weekday())
	}
	if currSeconds <= endSeconds {
		return scheduleIncludesDay(days, localNow.AddDate(0, 0, -1).Weekday())
	}
	return false
}

func scheduleIncludesDay(days []int32, weekday time.Weekday) bool {
	for _, day := range days {
		if int(day) == int(weekday) {
			return true
		}
	}
	return false
}

func clockSeconds(value time.Time) int {
	hour, minute, second := value.Clock()
	return hour*3600 + minute*60 + second
}

func isDeviceSilent(ctx context.Context, deviceID uuid.UUID, graceMins *int) (bool, error) {
	var grace int
	if graceMins != nil {
		grace = *graceMins
	} else {
		err := dbForContext(ctx).QueryRow(ctx,
			"SELECT grace_period_mins FROM devices WHERE id = $1", deviceID,
		).Scan(&grace)
		if err != nil || grace == 0 {
			grace = silenceGracePeriod
		}
	}
	if grace <= 0 {
		grace = silenceGracePeriod
	}

	// Use EXISTS instead of COUNT(*) to short-circuit on first matching row.
	// The enrollment readiness term is intentionally part of this boolean
	// query, preserving the established explicit-grace call contract while
	// ensuring a fresh enrollment gets one complete grace period.
	var hasDnsActivity bool
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM dns_logs
			 WHERE device_id = $1
			   AND queried_at > now() - INTERVAL '1 minute' * $2
		) OR EXISTS(
			SELECT 1 FROM devices
			 WHERE id = $1
			   AND enrolled_at > now() - INTERVAL '1 minute' * $2
		)`,
		deviceID, grace,
	).Scan(&hasDnsActivity)
	return !hasDnsActivity, err
}

func hasUnresolvedAlert(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var count int
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT count(*) FROM alerts
		 WHERE device_id = $1
		   AND resolved_at IS NULL
		   AND type IN ('vpn_suspected', 'silent', 'removed')`,
		deviceID,
	).Scan(&count)
	return count > 0, err
}

func BroadcastAlert(ctx context.Context, studentID, alertID, deviceID uuid.UUID, alertType string, score int, now time.Time) {
	// 1. Find the teacher (created_by of the student)
	var teacherID uuid.UUID
	var teacherFcmToken *string
	err := dbForContext(ctx).QueryRow(ctx,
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
		_ = dbForContext(ctx).QueryRow(ctx,
			"SELECT COALESCE(name, '') FROM devices WHERE id = $1", deviceID,
		).Scan(&deviceName)
		if deviceName == "" {
			deviceName = deviceID.String()
		}

		SafeGo(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			fcm.SendPush(ctx,
				*teacherFcmToken,
				"Vidi — Yüksek Risk Uyarısı",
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

func IsMaintenanceMode(ctx context.Context) (bool, error) {
	var raw json.RawMessage
	err := dbForContext(ctx).QueryRow(ctx, "SELECT value FROM system_settings WHERE key = 'maintenance_mode'").Scan(&raw)
	if err != nil {
		return false, err
	}
	var enabled bool
	if err := json.Unmarshal(raw, &enabled); err != nil {
		return false, err
	}
	return enabled, nil
}

var heartbeatTimeout = envInt("HEARTBEAT_TIMEOUT_MINUTES", 30)
var silenceGracePeriod = envInt("SILENCE_GRACE_PERIOD", 20)

func CheckRemoval(ctx context.Context, deviceID uuid.UUID, lastCheckin time.Time, studentID uuid.UUID, gracePeriodMins int, status string) (bool, error) {
	if gracePeriodMins == 0 {
		gracePeriodMins = heartbeatTimeout
	}

	if status == "removed" {
		return false, nil
	}

	if time.Since(lastCheckin) <= time.Duration(gracePeriodMins)*time.Minute {
		return false, nil
	}

	if _, err := dbForContext(ctx).Exec(ctx,
		"UPDATE devices SET status = 'removed' WHERE id = $1", deviceID,
	); err != nil {
		slog.Error("check_removal: status update failed", "device_id", deviceID, "err", err)
	}

	alertID := uuid.New()
	now := time.Now()
	if _, err := dbForContext(ctx).Exec(ctx,
		"INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged) VALUES ($1, $2, 'removed', 4, $3, false)",
		alertID, deviceID, now,
	); err != nil {
		slog.Error("check_removal: alert insert failed", "device_id", deviceID, "err", err)
	}

	slog.Info("device marked removed", "device_id", deviceID)

	BroadcastAlert(ctx, studentID, alertID, deviceID, "removed", 4, now)

	return true, nil
}
