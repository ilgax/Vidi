package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// overviewScreenTimeCategories is the fixed presentation order shared with the
// dashboard's summarizeStudentScreenTime reference. Labels and colors stay in
// the frontend.
var overviewScreenTimeCategories = []string{
	"games", "audio", "video", "images", "social", "news", "maps",
	"productivity", "accessibility", "other",
}

// androidScreenTimeCategoryIDs maps Android ApplicationInfo category ids to the
// fixed category ids. Unknown or missing ids belong to "other".
var androidScreenTimeCategoryIDs = map[int]string{
	0: "games",
	1: "audio",
	2: "video",
	3: "images",
	4: "social",
	5: "news",
	6: "maps",
	7: "productivity",
	8: "accessibility",
}

type overviewScreenTimeDevice struct {
	DeviceID  uuid.UUID
	StudentID uuid.UUID
}

type overviewScreenTimeObservationEntry struct {
	PackageName  string  `json:"package_name"`
	AppCategory  *int    `json:"app_category"`
	ForegroundMS float64 `json:"foreground_ms"`
}

type overviewScreenTimeObservation struct {
	StudentID         string
	DeviceID          string
	DayStart          time.Time
	CapturedAt        time.Time
	TotalForegroundMS *float64
	Entries           []overviewScreenTimeObservationEntry
}

type overviewScreenTimeCategory struct {
	ID        string  `json:"id"`
	AverageMS float64 `json:"average_ms"`
	Share     float64 `json:"share"`
}

type overviewScreenTimeCoverage struct {
	ReportingStudents int `json:"reporting_students"`
	TotalStudents     int `json:"total_students"`
	EligibleDevices   int `json:"eligible_devices"`
}

type overviewScreenTimeSummary struct {
	Window          string                       `json:"window"`
	Timezone        string                       `json:"timezone"`
	GeneratedAt     time.Time                    `json:"generated_at"`
	AverageMS       float64                      `json:"average_ms"`
	Coverage        overviewScreenTimeCoverage   `json:"coverage"`
	Categories      []overviewScreenTimeCategory `json:"categories"`
	PendingRequests int                          `json:"pending_requests"`
}

// overviewScreenTimeDayNumber matches the dashboard reference's Intl-based local
// calendar day: the UTC epoch-day number of the school-local Y/M/D.
func overviewScreenTimeDayNumber(timestamp time.Time, location *time.Location) int64 {
	local := timestamp.In(location)
	date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	return date.Unix() / 86_400
}

// summarizeOverviewScreenTime reproduces dashboard/src/components/charts/studentScreenTime.ts
// exactly: latest-per-device/day observations are already selected by the
// history read; this folds them into per-student day averages and then an
// equal-weight student average. Missing days are unknown, never zero.
func summarizeOverviewScreenTime(
	observations []overviewScreenTimeObservation,
	location *time.Location,
	now time.Time,
	window string,
	totalStudents int,
	eligibleDevices int,
	pendingRequests int,
	rangeDays ...int,
) overviewScreenTimeSummary {
	days := 30
	switch window {
	case "today":
		days = 1
	case "7d":
		days = 7
	}
	if len(rangeDays) > 0 {
		days = rangeDays[0]
	}
	today := overviewScreenTimeDayNumber(now, location)

	type studentTotals struct {
		days   map[int64]struct{}
		totals map[string]float64
	}
	students := make(map[string]*studentTotals)
	for _, observation := range observations {
		if observation.CapturedAt.IsZero() || observation.CapturedAt.After(now) {
			continue
		}
		dayAnchor := observation.DayStart
		if dayAnchor.IsZero() {
			dayAnchor = observation.CapturedAt
		}
		day := overviewScreenTimeDayNumber(dayAnchor, location)
		if day < today-int64(days)+1 || day > today {
			continue
		}
		if observation.TotalForegroundMS == nil || *observation.TotalForegroundMS < 0 {
			continue
		}
		student, ok := students[observation.StudentID]
		if !ok {
			student = &studentTotals{days: make(map[int64]struct{}), totals: make(map[string]float64)}
			students[observation.StudentID] = student
		}
		student.days[day] = struct{}{}
		remaining := *observation.TotalForegroundMS
		for _, entry := range observation.Entries {
			if entry.ForegroundMS <= 0 {
				continue
			}
			duration := entry.ForegroundMS
			if duration > remaining {
				duration = remaining
			}
			category := "other"
			if entry.AppCategory != nil {
				if mapped, ok := androidScreenTimeCategoryIDs[*entry.AppCategory]; ok {
					category = mapped
				}
			}
			student.totals[category] += float64(duration)
			remaining -= duration
		}
		// Any unassigned remainder (including a report with no entries) is Other.
		student.totals["other"] += float64(remaining)
	}

	totals := make(map[string]float64, len(overviewScreenTimeCategories))
	for _, student := range students {
		dayCount := float64(len(student.days))
		for category, value := range student.totals {
			totals[category] += value / dayCount
		}
	}
	var total float64
	for _, category := range overviewScreenTimeCategories {
		total += totals[category]
	}
	average := 0.0
	studentCount := len(students)
	if studentCount > 0 {
		average = total / float64(studentCount)
	}
	categories := make([]overviewScreenTimeCategory, 0, len(overviewScreenTimeCategories))
	if total > 0 {
		for _, id := range overviewScreenTimeCategories {
			value := totals[id]
			if value <= 0 {
				continue
			}
			categories = append(categories, overviewScreenTimeCategory{
				ID:        id,
				AverageMS: value / float64(studentCount),
				Share:     value / total,
			})
		}
	}
	return overviewScreenTimeSummary{
		Window:      window,
		Timezone:    location.String(),
		GeneratedAt: now,
		AverageMS:   average,
		Coverage: overviewScreenTimeCoverage{
			ReportingStudents: studentCount,
			TotalStudents:     totalStudents,
			EligibleDevices:   eligibleDevices,
		},
		Categories:      categories,
		PendingRequests: pendingRequests,
	}
}

// overviewScreenTimeClock is a test hook; production always reads the server
// clock so the aggregate and its generated_at stay request-scoped.
var overviewScreenTimeClock = func() time.Time { return time.Now().UTC() }

// HandleTeacherOverviewScreenTime aggregates the effective teacher scope's
// screen-time history in one bounded read. It is strictly read-only: it never
// creates or expires requests, sends push, or touches Media Activity.
func HandleTeacherOverviewScreenTime(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	window := r.URL.Query().Get("window")
	if window == "" {
		window = "today"
	}
	now := overviewScreenTimeClock()
	start, err := screenTimeWindowStart(window, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	scope, scopeErr := parseActivityScope(r)
	if scopeErr != nil {
		http.Error(w, scopeErr.Error(), http.StatusBadRequest)
		return
	}
	start, rangeEnd, err := activityScreenRange(r, start, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx := withActivityScope(r.Context(), scope)
	pool := dbForContext(ctx)
	totalStudents, err := countOverviewScreenTimeRoster(ctx, pool, t)
	if err != nil {
		overviewScreenTimeUnavailable(w, "roster read failed", err)
		return
	}
	devices, err := readOverviewScreenTimeDevices(ctx, pool, t)
	if err != nil {
		overviewScreenTimeUnavailable(w, "device read failed", err)
		return
	}
	deviceIDs := make([]uuid.UUID, 0, len(devices))
	studentByDevice := make(map[uuid.UUID]uuid.UUID, len(devices))
	for _, device := range devices {
		deviceIDs = append(deviceIDs, device.DeviceID)
		studentByDevice[device.DeviceID] = device.StudentID
	}
	pending, err := countOverviewScreenTimePendingRequests(ctx, pool, deviceIDs, now)
	if err != nil {
		overviewScreenTimeUnavailable(w, "pending read failed", err)
		return
	}
	observations, err := readOverviewScreenTimeObservations(ctx, pool, deviceIDs, studentByDevice, start, rangeEnd)
	if err != nil {
		overviewScreenTimeUnavailable(w, "history read failed", err)
		return
	}
	lastDay := rangeEnd
	if r.URL.Query().Get("until") != "" {
		lastDay = lastDay.Add(-time.Nanosecond)
	}
	days := int(overviewScreenTimeDayNumber(lastDay, schoolLocation()) - overviewScreenTimeDayNumber(start, schoolLocation()) + 1)
	summary := summarizeOverviewScreenTime(observations, schoolLocation(), lastDay, window, totalStudents, len(devices), pending, days)
	summary.GeneratedAt = now
	writeJSON(w, http.StatusOK, summary)
}

func overviewScreenTimeUnavailable(w http.ResponseWriter, stage string, err error) {
	slog.Error("overview screen-time summary failed", "stage", stage, "err", err)
	http.Error(w, "screen-time summary unavailable", http.StatusInternalServerError)
}

// countOverviewScreenTimeRoster mirrors the dashboard's existing overview
// denominator: dev accounts see all students, teachers see their own active
// students.
func countOverviewScreenTimeRoster(ctx context.Context, pool sqlExecutor, t teacherCtx) (int, error) {
	query := `SELECT count(*) FROM users WHERE role = 'student'`
	args := []any{}
	if t.Role != "dev" {
		query += ` AND is_active AND created_by = $1`
		args = append(args, t.ID)
	}
	query, args = appendActivityScope(ctx, query, args, "users.id", "")
	var count int
	if err := pool.QueryRow(ctx, query, args...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// readOverviewScreenTimeDevices lists enrolled Android devices whose student is
// in the effective roster. The enrollment generation is deliberately never read:
// it is a Media Activity upload binding, not a screen-time eligibility filter.
func readOverviewScreenTimeDevices(ctx context.Context, pool sqlExecutor, t teacherCtx) ([]overviewScreenTimeDevice, error) {
	query := `SELECT d.id, d.student_id FROM devices d JOIN users u ON u.id = d.student_id
 WHERE d.platform = 'android' AND d.removed_at IS NULL AND u.role = 'student'`
	args := []any{}
	if t.Role != "dev" {
		query += ` AND u.is_active AND u.created_by = $1`
		args = append(args, t.ID)
	}
	query, args = appendActivityScope(ctx, query, args, "u.id", "d.id")
	rows, err := pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := make([]overviewScreenTimeDevice, 0)
	for rows.Next() {
		var device overviewScreenTimeDevice
		if err := rows.Scan(&device.DeviceID, &device.StudentID); err != nil {
			return nil, err
		}
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

// countOverviewScreenTimePendingRequests counts unexpired pending requests
// without creating, expiring, or extending any row.
func countOverviewScreenTimePendingRequests(ctx context.Context, pool sqlExecutor, deviceIDs []uuid.UUID, now time.Time) (int, error) {
	if len(deviceIDs) == 0 {
		return 0, nil
	}
	var pending int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM screen_time_requests
		 WHERE status = 'pending' AND expires_at > $2 AND device_id = ANY($1)`,
		deviceIDs, now,
	).Scan(&pending); err != nil {
		return 0, err
	}
	return pending, nil
}

// readOverviewScreenTimeObservations selects the same authoritative daily
// observations as readScreenTimeHistory, once for every eligible device, in a
// fixed number of queries. Entries ship in the same read for a consistent
// snapshot; only summary fields are selected.
func readOverviewScreenTimeObservations(
	ctx context.Context,
	pool sqlExecutor,
	deviceIDs []uuid.UUID,
	studentByDevice map[uuid.UUID]uuid.UUID,
	start, now time.Time,
) ([]overviewScreenTimeObservation, error) {
	if len(deviceIDs) == 0 {
		return nil, nil
	}
	rows, err := pool.Query(ctx, `WITH daily AS (
        SELECT DISTINCT ON (device_id, range_start) id, device_id, range_start, captured_at, total_foreground_ms
        FROM screen_time_requests
        WHERE device_id = ANY($1) AND status = 'completed'
          AND range_start >= $2 AND range_start <= $3 AND captured_at <= $3
        ORDER BY device_id, range_start, captured_at DESC, completed_at DESC, id DESC
    ) SELECT d.device_id, d.range_start, d.captured_at, d.total_foreground_ms,
        COALESCE((SELECT jsonb_agg(jsonb_build_object('package_name', e.package_name,
            'app_category', e.app_category, 'foreground_ms', e.foreground_ms)
            ORDER BY e.foreground_ms DESC, e.package_name) FROM screen_time_entries e
            WHERE e.request_id = d.id AND `+stealthVisible("d.device_id", "e.package_name")+`), '[]'::jsonb)
        FROM daily d ORDER BY d.device_id, d.range_start`, deviceIDs, start, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	observations := make([]overviewScreenTimeObservation, 0)
	for rows.Next() {
		var observation overviewScreenTimeObservation
		var deviceID uuid.UUID
		var total *int64
		var entries []byte
		if err := rows.Scan(&deviceID, &observation.DayStart, &observation.CapturedAt, &total, &entries); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(entries, &observation.Entries); err != nil {
			return nil, err
		}
		// Re-derive the student from the authorized device list so an unowned
		// student can never contribute through a stale row.
		studentID, ok := studentByDevice[deviceID]
		if !ok {
			continue
		}
		observation.DeviceID = deviceID.String()
		observation.StudentID = studentID.String()
		if total != nil {
			value := float64(*total)
			observation.TotalForegroundMS = &value
		}
		observations = append(observations, observation)
	}
	return observations, rows.Err()
}
