package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Authorized diagnostic mode is intentionally process-local.
var devModeDevices sync.Map

func SetDevMode(deviceID uuid.UUID, enabled bool) {
	if enabled {
		devModeDevices.Store(deviceID, true)
	} else {
		devModeDevices.Delete(deviceID)
	}
}

func IsDevMode(deviceID uuid.UUID) bool {
	_, ok := devModeDevices.Load(deviceID)
	return ok
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		var i int
		if _, err := fmt.Sscanf(v, "%d", &i); err == nil {
			return i
		}
	}
	return def
}

func isStudentInActiveHours(ctx context.Context, studentID uuid.UUID) (bool, error) {
	return isStudentInActiveHoursAt(ctx, studentID, time.Now())
}

func isStudentInActiveHoursAt(ctx context.Context, studentID uuid.UUID, now time.Time) (bool, error) {
	// Query schedules for this student
	rows, err := dbForContext(ctx).Query(ctx, "SELECT days_of_week, date '2000-01-01' + start_time, date '2000-01-01' + end_time, timezone FROM schedules WHERE student_id = $1", studentID)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	hasSchedules := false

	for rows.Next() {
		hasSchedules = true
		var days []int32
		var startTime, endTime time.Time // Timestamp anchors preserve time-of-day while supporting pgx's time.Time codec.
		var tzStr string

		if err := rows.Scan(&days, &startTime, &endTime, &tzStr); err != nil {
			return false, err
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
