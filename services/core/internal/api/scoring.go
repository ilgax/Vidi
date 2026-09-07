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
	"github.com/jackc/pgx/v5/pgconn"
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
      AND type = $3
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

func ScoreCheckin(ctx context.Context, deviceID uuid.UUID, studentID uuid.UUID, ipInfo *intel.IPInfo) (int, error) {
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

	// 4. DNS silence — uses the fixed DNS-silence threshold (2h default)
	// independent of management offline and of the legacy grace_period_mins.
	// While an Android client explicitly reports emergency DNS fallback
	// (protection_health.dns_protection = degraded), isDeviceSilent returns
	// not-silent, so no DNS-silence state is created or maintained for the
	// duration of the emergency mode.
	isInActive, err := isStudentInActiveHours(ctx, studentID)
	if err == nil && isInActive {
		isSilent, silenceErr := isDeviceSilent(ctx, deviceID)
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

	// Broadcast alert
	BroadcastAlert(ctx, studentID, alertID, deviceID, alertType, score, now)

	return score, nil
}

// recoverVPNDevice resolves the derived VPN risk alert only after IP
// intelligence has confirmed that the current address adds no network-risk
// score. Enrollment and legacy device columns are never mutated here.
func recoverVPNDevice(ctx context.Context, deviceID, studentID uuid.UUID) {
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

// recoverSilentDevice resolves the derived silent alert as soon as DNS
// activity returns, allowing a later silence period to create a new alert.
// It never mutates devices.status.
func recoverSilentDevice(ctx context.Context, deviceID, studentID uuid.UUID) {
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

func isDeviceSilent(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	activity, err := loadRecentDNSActivity(ctx, deviceID)
	if err != nil {
		return false, err
	}
	// While the client explicitly reports emergency DNS fallback
	// (dns_protection = degraded), missing Vidi logs are not silence: the
	// device resolves through its underlying network and those queries are
	// never Vidi logs by design. The teacher-facing dns_status independently
	// shows "degraded" (overriding "silent").
	if activity.degraded {
		return false, nil
	}
	if activity.fresh {
		return false, nil
	}
	info, err := loadDNSGraceInfo(ctx, deviceID)
	if err != nil {
		return false, err
	}
	return !dnsWarmupActive(info, time.Now()), nil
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
	// 1. Find the active teacher (created_by of the student). Soft-deleted
	// teachers remain in users to preserve student history, but are inactive.
	var teacherID uuid.UUID
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT u.id FROM users u
		 WHERE u.id = (SELECT created_by FROM users WHERE id = $1)
		   AND u.is_active = true AND u.role IN ('teacher', 'dev')`,
		studentID,
	).Scan(&teacherID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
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
	if score >= fcmThreshold {
		teacherFcmTokens := loadTeacherFCMTokens(ctx, teacherID)
		if len(teacherFcmTokens) == 0 {
			return
		}
		alertNames := map[string]string{
			"vpn_suspected": "VPN Şüphesi",
			"silent":        "Sessizlik",
			"removed":       "Kaldırıldı",
			"offline":       "Çevrimdışı",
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

		for _, token := range teacherFcmTokens {
			token := token
			SafeGo(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				fcm.SendPushWithData(ctx,
					token,
					"Vidi — Yüksek Risk Uyarısı",
					fmt.Sprintf("%s isimli cihaz %d puan aldı (%s)", deviceName, score, alertName),
					map[string]string{"recipient_user_id": teacherID.String()},
				)
			})
		}
	}
}

func loadTeacherFCMTokens(ctx context.Context, teacherID uuid.UUID) []string {
	seen := make(map[string]struct{})
	tokens := make([]string, 0, 2)
	add := func(token string) {
		if token == "" {
			return
		}
		if _, ok := seen[token]; ok {
			return
		}
		seen[token] = struct{}{}
		tokens = append(tokens, token)
	}
	rows, err := dbForContext(ctx).Query(ctx,
		`SELECT t.token FROM user_fcm_tokens t
		 JOIN users u ON u.id = t.user_id
		 WHERE u.id = $1 AND u.is_active = true AND u.role IN ('teacher', 'dev')`,
		teacherID,
	)
	if err != nil || rows == nil {
		// Only a missing registration table justifies rolling-deployment
		// fallback. Other failures must not revive a stale legacy registration.
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42P01" {
			slog.Warn("broadcast: failed to load teacher FCM registrations", "user_id", teacherID, "err", err)
			return nil
		}
		// Re-read both account status and the legacy token. A snapshot from the
		// initial owner lookup may predate revocation or a shared-browser login.
		var legacy *string
		err = dbForContext(ctx).QueryRow(ctx,
			`SELECT fcm_token FROM users
			 WHERE id = $1 AND is_active = true AND role IN ('teacher', 'dev')`,
			teacherID,
		).Scan(&legacy)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.Warn("broadcast: failed to load legacy teacher FCM registration", "user_id", teacherID, "err", err)
			}
			return nil
		}
		if legacy != nil {
			add(*legacy)
		}
		return tokens
	}
	defer rows.Close()
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			slog.Warn("broadcast: failed to read teacher FCM registrations", "user_id", teacherID, "err", err)
			return nil
		}
		add(token)
	}
	if err := rows.Err(); err != nil {
		slog.Warn("broadcast: FCM registration query failed", "user_id", teacherID, "err", err)
		return nil
	}
	// A successful table query is authoritative. Do not fall back to the
	// mutable legacy column: a token may have moved to another account during a
	// shared-browser login, and sending it here would cross account ownership.
	return tokens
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

// Removal is reserved for explicit unenrollment flows (mdm.CheckOut, teacher
// removal). Timeouts never produce a removal; a stale management contact
// produces the independent offline signal instead.
