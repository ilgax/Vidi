//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// overviewScreenTimeTestSchema mirrors the production Alembic definitions for
// the screen-time and Media Activity tables, including the enrollment
// generation column added after the media tables.
const overviewScreenTimeTestSchema = `
CREATE TABLE screen_time_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    requested_by uuid NOT NULL,
    status text NOT NULL DEFAULT 'pending',
    requested_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    range_start timestamptz NOT NULL,
    range_end timestamptz NOT NULL,
    completed_at timestamptz,
    failure_code text,
    captured_at timestamptz,
    device_timezone text,
    total_foreground_ms bigint,
    CONSTRAINT ck_st_requests_total CHECK (total_foreground_ms IS NULL OR total_foreground_ms >= 0),
    CONSTRAINT ck_st_requests_completed CHECK (status <> 'completed' OR (completed_at IS NOT NULL AND total_foreground_ms IS NOT NULL))
);
CREATE INDEX ix_st_requests_scope ON screen_time_requests(device_id, status, range_start);
CREATE UNIQUE INDEX uq_st_requests_pending ON screen_time_requests(device_id) WHERE status = 'pending';
CREATE TABLE screen_time_entries (
    request_id uuid NOT NULL REFERENCES screen_time_requests(id) ON DELETE CASCADE,
    package_name text NOT NULL,
    app_label text,
    foreground_ms bigint NOT NULL CHECK (foreground_ms > 0),
    app_category integer,
    PRIMARY KEY (request_id, package_name)
);
CREATE TABLE media_activities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    client_activity_id uuid NOT NULL,
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    package_name text NOT NULL,
    app_name text NOT NULL,
    title text,
    creator text,
    subtitle text,
    media_duration_ms bigint,
    first_started_at timestamptz NOT NULL,
    last_ended_at timestamptz NOT NULL,
    observed_playing_ms bigint NOT NULL CHECK (observed_playing_ms >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_media_activities_client_activity UNIQUE (device_id, client_activity_id)
);
CREATE TABLE media_activity_intervals (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    client_interval_id uuid NOT NULL,
    media_activity_id uuid NOT NULL REFERENCES media_activities(id) ON DELETE CASCADE,
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    ended_at timestamptz NOT NULL,
    played_ms bigint NOT NULL CHECK (played_ms >= 0),
    end_reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_media_activity_intervals_client UNIQUE (media_activity_id, client_interval_id)
);
`

// countingDB wraps the real pool and records executed statements so tests can
// prove a fixed query budget, zero writes, and zero Media Activity reads.
type countingDB struct {
	db.DB
	mu      sync.Mutex
	queries []string
	execs   int
}

func (c *countingDB) record(sql string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queries = append(c.queries, sql)
}

func (c *countingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.record(sql)
	return c.DB.Query(ctx, sql, args...)
}

func (c *countingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	c.record(sql)
	return c.DB.QueryRow(ctx, sql, args...)
}

func (c *countingDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	c.mu.Lock()
	c.execs++
	c.mu.Unlock()
	return c.DB.Exec(ctx, sql, args...)
}

func (c *countingDB) Begin(ctx context.Context) (pgx.Tx, error) {
	starter, ok := c.DB.(txStarter)
	if !ok {
		return nil, context.DeadlineExceeded
	}
	return starter.Begin(ctx)
}

func (c *countingDB) counts() (int, int, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.queries), c.execs, append([]string(nil), c.queries...)
}

func (c *countingDB) readsMediaTables() bool {
	_, _, statements := c.counts()
	for _, statement := range statements {
		if strings.Contains(statement, "media_activit") {
			return true
		}
	}
	return false
}

func newOverviewAggregateFixture(t *testing.T) (incidentFixture, *countingDB, *pgxpool.Pool) {
	t.Helper()
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, overviewScreenTimeTestSchema)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, "ALTER TABLE devices ADD media_enrollment_generation uuid NOT NULL DEFAULT gen_random_uuid()")
	require.NoError(t, err)
	// Start from an empty application scope so each test seeds exactly what it
	// asserts. TRUNCATE CASCADE also clears the incident fixture defaults.
	_, err = f.pool.Exec(f.ctx, `TRUNCATE users, devices, screen_time_requests, screen_time_entries,
 media_activities, media_activity_intervals, alerts, android_user_switch_events CASCADE`)
	require.NoError(t, err)
	counter := &countingDB{DB: f.pool}
	return f, counter, f.pool
}

func overviewAggregateRequest(f incidentFixture, counter *countingDB, t teacherCtx, window string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("GET", "/api/teacher/overview/screen-time?window="+window, nil)
	request = withTeacher(request, t)
	request = request.WithContext(withDBPool(request.Context(), counter))
	response := httptest.NewRecorder()
	HandleTeacherOverviewScreenTime(response, request)
	return response
}

func decodeOverviewResponse(t *testing.T, response *httptest.ResponseRecorder) overviewScreenTimeSummary {
	t.Helper()
	require.Equal(t, 200, response.Code, response.Body.String())
	var envelope struct {
		Data overviewScreenTimeSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
	return envelope.Data
}

func seedOverviewParityCase(t *testing.T, f incidentFixture, testCase overviewParityFixture) {
	t.Helper()
	for _, student := range testCase.Students {
		_, err := f.pool.Exec(f.ctx,
			`INSERT INTO users(id, role, is_active, created_by) VALUES($1, 'student', true, $2)`,
			uuid.MustParse(student), f.teacher)
		require.NoError(t, err)
	}
	for _, device := range testCase.Devices {
		_, err := f.pool.Exec(f.ctx,
			`INSERT INTO devices(id, student_id, platform, removed_at) VALUES($1, $2, 'android', NULL)`,
			uuid.MustParse(device.ID), uuid.MustParse(device.StudentID))
		require.NoError(t, err)
	}
	location, err := time.LoadLocation(testCase.Timezone)
	require.NoError(t, err)
	for _, report := range testCase.Reports {
		if report.Snapshot.TotalForegroundMS == nil || *report.Snapshot.TotalForegroundMS < 0 {
			continue
		}
		captured, err := time.Parse(time.RFC3339, report.Snapshot.CapturedAt)
		require.NoError(t, err)
		local := captured.In(location)
		rangeStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
		if report.Snapshot.DayStart != nil {
			// The database stores range_start; the history read derives the day
			// from it exactly like the reference uses day_start.
			rangeStart, err = time.Parse(time.RFC3339, *report.Snapshot.DayStart)
			require.NoError(t, err)
		}
		requestID := uuid.New()
		_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end,
    captured_at, completed_at, device_timezone, total_foreground_ms)
   VALUES($1,$2,$3,'completed',$4,$4,$5,$6,$4,$4,$7,$8)`,
			requestID, uuid.MustParse(report.DeviceID), f.teacher,
			captured, rangeStart, rangeStart.Add(24*time.Hour), testCase.Timezone,
			int64(*report.Snapshot.TotalForegroundMS))
		require.NoError(t, err)
		for _, entry := range report.Snapshot.Entries {
			if entry.ForegroundMS == nil || *entry.ForegroundMS <= 0 {
				continue
			}
			_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_entries
   (request_id, package_name, app_label, foreground_ms, app_category) VALUES($1,$2,'Fixture',$3,$4)`,
				requestID, entry.PackageName, int64(*entry.ForegroundMS), entry.AppCategory)
			require.NoError(t, err)
		}
	}
	now, err := time.Parse(time.RFC3339, testCase.Now)
	require.NoError(t, err)
	for i := 0; i < testCase.Scope.PendingRequests; i++ {
		_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
   VALUES($1,$2,$3,'pending',$4,$5,$4,$5)`,
			uuid.New(), uuid.MustParse(testCase.Devices[i%len(testCase.Devices)].ID), f.teacher,
			now.Add(-time.Minute), now.Add(9*time.Minute))
		require.NoError(t, err)
	}
	// An expired pending row must neither count nor be mutated by the read. The
	// production pending uniqueness constraint allows only one pending row per
	// device, so use a device outside the unexpired set.
	_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
   VALUES($1,$2,$3,'pending',$4,$5,$4,$5)`,
		uuid.New(), uuid.MustParse(testCase.Devices[len(testCase.Devices)-1].ID), f.teacher,
		now.Add(-20*time.Minute), now.Add(-10*time.Minute))
	require.NoError(t, err)
}

// TestOverviewScreenTimePostgresParityWithSharedFixture runs the same shared
// fixture as the dashboard reference test through the real database read path.
func TestOverviewScreenTimePostgresParityWithSharedFixture(t *testing.T) {
	for _, testCase := range loadOverviewParityFixture(t) {
		if testCase.Name == "no_valid_observations" {
			// The reference tolerates a null total; production's completed CHECK
			// constraint makes that row unrepresentable.
			continue
		}
		t.Run(testCase.Name, func(t *testing.T) {
			t.Setenv("SCHOOL_TIMEZONE", testCase.Timezone)
			now, err := time.Parse(time.RFC3339, testCase.Now)
			require.NoError(t, err)
			previousClock := overviewScreenTimeClock
			overviewScreenTimeClock = func() time.Time { return now }
			t.Cleanup(func() { overviewScreenTimeClock = previousClock })

			f, counter, _ := newOverviewAggregateFixture(t)
			seedOverviewParityCase(t, f, testCase)
			response := overviewAggregateRequest(f, counter, teacherCtx{ID: f.teacher, Role: "teacher"}, testCase.Window)
			summary := decodeOverviewResponse(t, response)

			require.Equal(t, testCase.Window, summary.Window)
			require.Equal(t, testCase.Timezone, summary.Timezone)
			require.Equal(t, now.Unix(), summary.GeneratedAt.Unix())
			require.Equal(t, testCase.Expected.Coverage.ReportingStudents, summary.Coverage.ReportingStudents)
			require.Equal(t, testCase.Expected.Coverage.TotalStudents, summary.Coverage.TotalStudents)
			require.Equal(t, testCase.Expected.Coverage.EligibleDevices, summary.Coverage.EligibleDevices)
			require.Equal(t, testCase.Scope.PendingRequests, summary.PendingRequests)
			require.InDelta(t, testCase.Expected.AverageMS, summary.AverageMS, 1e-6)
			require.Len(t, summary.Categories, len(testCase.Expected.Categories))
			for i, expected := range testCase.Expected.Categories {
				require.Equal(t, expected.ID, summary.Categories[i].ID)
				require.InDelta(t, expected.AverageMS, summary.Categories[i].AverageMS, 1e-6)
				require.InDelta(t, expected.Share, summary.Categories[i].Share, 1e-12)
			}
			queryCount, execs, statements := counter.counts()
			require.Zero(t, execs)
			require.LessOrEqual(t, queryCount, 8)
			for _, statement := range statements {
				require.NotContains(t, statement, "media_activit")
			}
			require.NotContains(t, response.Body.String(), "enrollment_generation")
			require.NotContains(t, response.Body.String(), "Fixture")
		})
	}
}

func seedOverviewBudgetScope(t *testing.T, f incidentFixture, devices int, now time.Time, rangeStart time.Time) {
	t.Helper()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO users(id, role, is_active, created_by)
 SELECT gen_random_uuid(), 'student', true, $1 FROM generate_series(1, $2)`, f.teacher, devices)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO devices(id, student_id, platform, removed_at, media_enrollment_generation)
 SELECT gen_random_uuid(), u.id, 'android', NULL, gen_random_uuid()
 FROM users u WHERE u.created_by = $1 AND u.role = 'student'`, f.teacher)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end,
    captured_at, completed_at, total_foreground_ms)
 SELECT gen_random_uuid(), d.id, $1, 'completed', $2::timestamptz, $2::timestamptz, $3, $2::timestamptz,
    $2::timestamptz - interval '30 minutes', $2::timestamptz, 3600000
 FROM devices d JOIN users u ON u.id = d.student_id WHERE u.created_by = $1`, f.teacher, now, rangeStart)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_entries(request_id, package_name, app_label, foreground_ms, app_category)
 SELECT r.id, 'app.one', 'One', 1200000, 4
 FROM screen_time_requests r JOIN devices d ON d.id = r.device_id JOIN users u ON u.id = d.student_id
 WHERE u.created_by = $1`, f.teacher)
	require.NoError(t, err)
}

// TestOverviewScreenTimePostgresQueryBudgetIsConstant proves the aggregate uses
// a fixed number of set-based reads as the device count grows.
func TestOverviewScreenTimePostgresQueryBudgetIsConstant(t *testing.T) {
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Istanbul")
	now := time.Now().UTC()
	rangeStart, err := screenTimeWindowStart("today", now)
	require.NoError(t, err)
	var baseline int
	for _, devices := range []int{10, 100, 500} {
		t.Run(strconv.Itoa(devices), func(t *testing.T) {
			f, counter, _ := newOverviewAggregateFixture(t)
			seedOverviewBudgetScope(t, f, devices, now, rangeStart)
			started := time.Now()
			response := overviewAggregateRequest(f, counter, teacherCtx{ID: f.teacher, Role: "teacher"}, "today")
			elapsed := time.Since(started)
			summary := decodeOverviewResponse(t, response)
			require.Equal(t, devices, summary.Coverage.ReportingStudents)
			require.Equal(t, devices, summary.Coverage.EligibleDevices)
			queryCount, execs, _ := counter.counts()
			t.Logf("%d devices: %d queries, %s", devices, queryCount, elapsed)
			require.Zero(t, execs)
			require.LessOrEqual(t, queryCount, 8)
			if baseline == 0 {
				baseline = queryCount
			}
			require.Equal(t, baseline, queryCount, "query count must not grow with devices")
		})
	}
}

// TestOverviewScreenTimePostgresScopeMediaIndependenceAndReadOnly covers
// ownership scoping, transfer revocation, media coexistence, read-only
// behavior, and the absence of Media Activity reads.
// TestOverviewScreenTimePostgresScopeMediaIndependenceAndReadOnly covers
// ownership scoping, transfer revocation, media coexistence, read-only
// behavior, and the absence of Media Activity reads.
func TestOverviewScreenTimePostgresScopeMediaIndependenceAndReadOnly(t *testing.T) {
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Istanbul")
	now := time.Now().UTC()
	location, err := time.LoadLocation("Europe/Istanbul")
	require.NoError(t, err)
	local := now.In(location)
	rangeStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)

	f, counter, _ := newOverviewAggregateFixture(t)
	seedReport := func(student, device uuid.UUID, total int64, entries []overviewScreenTimeObservationEntry) {
		t.Helper()
		requestID := uuid.New()
		_, err := f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end,
    captured_at, completed_at, total_foreground_ms)
   VALUES($1,$2,$3,'completed',$4,$4,$5,$6,$4,$4,$7)`,
			requestID, device, f.teacher, now, rangeStart, rangeStart.Add(24*time.Hour), total)
		require.NoError(t, err)
		for _, entry := range entries {
			_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_entries(request_id, package_name, app_label, foreground_ms, app_category)
   VALUES($1,$2,'Fixture',$3,$4)`, requestID, entry.PackageName, int64(entry.ForegroundMS), entry.AppCategory)
			require.NoError(t, err)
		}
	}
	newStudent := func(active bool, owner uuid.UUID) uuid.UUID {
		t.Helper()
		id := uuid.New()
		_, err := f.pool.Exec(f.ctx, `INSERT INTO users(id, role, is_active, created_by) VALUES($1,'student',$2,$3)`, id, active, owner)
		require.NoError(t, err)
		return id
	}
	newDevice := func(student uuid.UUID, platform string, removed bool) uuid.UUID {
		t.Helper()
		id := uuid.New()
		var removedAt *time.Time
		if removed {
			removedAt = &now
		}
		_, err := f.pool.Exec(f.ctx, `INSERT INTO devices(id, student_id, platform, removed_at) VALUES($1,$2,$3,$4)`, id, student, platform, removedAt)
		require.NoError(t, err)
		return id
	}
	addMedia := func(device uuid.UUID, title string, played int64) {
		t.Helper()
		activityID, intervalID := uuid.New(), uuid.New()
		_, err := f.pool.Exec(f.ctx, `INSERT INTO media_activities
   (id, client_activity_id, device_id, package_name, app_name, title, first_started_at, last_ended_at, observed_playing_ms)
   VALUES($1,$2,$3,'com.media.app','Media',$4,$5,$6,$7)`,
			activityID, uuid.New(), device, title, now.Add(-2*time.Hour), now.Add(-time.Hour), played)
		require.NoError(t, err)
		_, err = f.pool.Exec(f.ctx, `INSERT INTO media_activity_intervals
   (id, client_interval_id, media_activity_id, device_id, started_at, ended_at, played_ms, end_reason)
   VALUES($1,$2,$3,$4,$5,$6,$7,'paused')`,
			intervalID, uuid.New(), activityID, device, now.Add(-2*time.Hour), now.Add(-time.Hour), played)
		require.NoError(t, err)
	}
	pointer := func(value int) *int { return &value }

	// Teacher scope: two reporting devices (one zero-use), one media-only
	// student, one inactive student, plus iOS, removed, and other-teacher rows
	// that must never contribute.
	reportingStudent := newStudent(true, f.teacher)
	reportingDevice := newDevice(reportingStudent, "android", false)
	zeroUseStudent := newStudent(true, f.teacher)
	zeroUseDevice := newDevice(zeroUseStudent, "android", false)
	mediaOnlyStudent := newStudent(true, f.teacher)
	mediaOnlyDevice := newDevice(mediaOnlyStudent, "android", false)
	inactiveStudent := newStudent(false, f.teacher)
	inactiveDevice := newDevice(inactiveStudent, "android", false)
	iosDevice := newDevice(reportingStudent, "ios", false)
	removedDevice := newDevice(reportingStudent, "android", true)
	otherStudent := newStudent(true, f.other)
	otherDevice := newDevice(otherStudent, "android", false)

	seedReport(reportingStudent, reportingDevice, 3600000, []overviewScreenTimeObservationEntry{
		{PackageName: "app.social", AppCategory: pointer(4), ForegroundMS: 3600000},
	})
	seedReport(zeroUseStudent, zeroUseDevice, 0, nil)
	seedReport(inactiveStudent, inactiveDevice, 9999000, []overviewScreenTimeObservationEntry{
		{PackageName: "app.games", AppCategory: pointer(0), ForegroundMS: 9999000},
	})
	seedReport(otherStudent, otherDevice, 8888000, []overviewScreenTimeObservationEntry{
		{PackageName: "app.games", AppCategory: pointer(0), ForegroundMS: 8888000},
	})
	seedReport(reportingStudent, iosDevice, 7777000, []overviewScreenTimeObservationEntry{
		{PackageName: "app.video", AppCategory: pointer(2), ForegroundMS: 7777000},
	})
	seedReport(reportingStudent, removedDevice, 6666000, []overviewScreenTimeObservationEntry{
		{PackageName: "app.news", AppCategory: pointer(5), ForegroundMS: 6666000},
	})

	// A media-only student holds media rows, and the zero-use student has
	// nonzero media, which must not synthesize screen time.
	addMedia(mediaOnlyDevice, "Media Only Title", 1234567)
	addMedia(zeroUseDevice, "Zero Use Title", 7654321)

	// One unexpired pending request counts; one expired pending row must not be
	// counted nor mutated by the read-only handler.
	pendingID := uuid.New()
	_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
   VALUES($1,$2,$3,'pending',$4,$5,$4,$5)`, pendingID, reportingDevice, f.teacher,
		now.Add(-time.Minute), now.Add(9*time.Minute))
	require.NoError(t, err)
	expiredPendingID := uuid.New()
	_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
   VALUES($1,$2,$3,'pending',$4,$5,$4,$5)`, expiredPendingID, zeroUseDevice, f.teacher,
		now.Add(-20*time.Minute), now.Add(-10*time.Minute))
	require.NoError(t, err)

	teacherResponse := overviewAggregateRequest(f, counter, teacherCtx{ID: f.teacher, Role: "teacher"}, "today")
	summary := decodeOverviewResponse(t, teacherResponse)
	// Reporting: the 3.6M student and the zero-use student. The media-only
	// student counts in the denominator, not the numerator.
	require.Equal(t, 2, summary.Coverage.ReportingStudents)
	require.Equal(t, 3, summary.Coverage.TotalStudents)
	require.Equal(t, 3, summary.Coverage.EligibleDevices)
	require.Equal(t, 1, summary.PendingRequests)
	require.InDelta(t, 1800000, summary.AverageMS, 1e-6)
	require.Len(t, summary.Categories, 1)
	require.Equal(t, "social", summary.Categories[0].ID)
	require.NotContains(t, teacherResponse.Body.String(), "Title")
	require.NotContains(t, teacherResponse.Body.String(), "media")
	queryCount, execs, statements := counter.counts()
	require.Zero(t, execs)
	require.LessOrEqual(t, queryCount, 8)
	for _, statement := range statements {
		require.NotContains(t, statement, "media_activit")
	}

	// The expired pending row is untouched: the endpoint is strictly read-only.
	var status string
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT status FROM screen_time_requests WHERE id = $1`, expiredPendingID).Scan(&status))
	require.Equal(t, "pending", status)

	// Adding media rows after the read cannot change any screen-time output.
	previousClock := overviewScreenTimeClock
	overviewScreenTimeClock = func() time.Time { return now }
	defer func() { overviewScreenTimeClock = previousClock }()
	addMedia(reportingDevice, "Another Title", 9999999)
	countBeforeMediaRead, _, _ := counter.counts()
	afterMedia := decodeOverviewResponse(t, overviewAggregateRequest(f, counter, teacherCtx{ID: f.teacher, Role: "teacher"}, "today"))
	require.Equal(t, summary.AverageMS, afterMedia.AverageMS)
	require.Equal(t, summary.Categories, afterMedia.Categories)
	require.Equal(t, summary.Coverage, afterMedia.Coverage)
	require.Equal(t, summary.PendingRequests, afterMedia.PendingRequests)
	afterCount, _, afterStatements := counter.counts()
	require.Equal(t, 4, afterCount-countBeforeMediaRead, "media rows must not change the read budget")
	for _, statement := range afterStatements {
		require.NotContains(t, statement, "media_activit")
	}

	// Other teachers never see this scope.
	otherSummary := decodeOverviewResponse(t, overviewAggregateRequest(f, counter, teacherCtx{ID: f.other, Role: "teacher"}, "today"))
	require.Equal(t, 1, otherSummary.Coverage.ReportingStudents)
	require.Equal(t, 1, otherSummary.Coverage.TotalStudents)
	require.InDelta(t, 8888000, otherSummary.AverageMS, 1e-6)

	// A dev acting for the teacher sees the teacher scope, not the dev's wider one.
	impersonated := decodeOverviewResponse(t, overviewAggregateRequest(f, counter,
		teacherCtx{ID: f.teacher, Role: "teacher", ActorID: f.dev, ActorRole: "dev"}, "today"))
	require.Equal(t, summary.Coverage, impersonated.Coverage)
	require.InDelta(t, summary.AverageMS, impersonated.AverageMS, 1e-6)

	// A real dev sees every student scope, including the inactive student's
	// device, while iOS and removed devices stay out.
	devSummary := decodeOverviewResponse(t, overviewAggregateRequest(f, counter, teacherCtx{ID: f.dev, Role: "dev"}, "today"))
	require.Equal(t, 5, devSummary.Coverage.TotalStudents)
	require.Equal(t, 5, devSummary.Coverage.EligibleDevices)

	// Transferring the reporting student away revokes the contribution.
	_, err = f.pool.Exec(f.ctx, `UPDATE users SET created_by = $1 WHERE id = $2`, f.other, reportingStudent)
	require.NoError(t, err)
	transferred := decodeOverviewResponse(t, overviewAggregateRequest(f, counter, teacherCtx{ID: f.teacher, Role: "teacher"}, "today"))
	require.Equal(t, 1, transferred.Coverage.ReportingStudents)
	require.Equal(t, 2, transferred.Coverage.TotalStudents)
	require.InDelta(t, 0, transferred.AverageMS, 1e-6)
}

// TestOverviewScreenTimeMigratedSchemaProbe runs the aggregate against the real
// production Alembic migration chain. The Admin migration-chain test creates
// the database, seeds the shared fixture, and invokes this probe with
// VIDI_OVERVIEW_SCREEN_TIME_PROBE. It skips everywhere else, so it never
// silently counts as an executed assertion without the migrated schema.
func TestOverviewScreenTimeMigratedSchemaProbe(t *testing.T) {
	raw := os.Getenv("VIDI_OVERVIEW_SCREEN_TIME_PROBE")
	if raw == "" {
		t.Skip("VIDI_OVERVIEW_SCREEN_TIME_PROBE is not set")
	}
	var probeConfig struct {
		DSN     string `json:"dsn"`
		Fixture string `json:"fixture"`
		Case    string `json:"case"`
		Teacher string `json:"teacher"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &probeConfig))
	require.NotEmpty(t, probeConfig.DSN)

	var testCase *overviewParityFixture
	for _, candidate := range loadOverviewParityFixtureFrom(t, probeConfig.Fixture) {
		if candidate.Name == probeConfig.Case {
			value := candidate
			testCase = &value
			break
		}
	}
	require.NotNil(t, testCase, "fixture case %s", probeConfig.Case)

	now, err := time.Parse(time.RFC3339, testCase.Now)
	require.NoError(t, err)
	previousClock := overviewScreenTimeClock
	overviewScreenTimeClock = func() time.Time { return now }
	defer func() { overviewScreenTimeClock = previousClock }()

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, probeConfig.DSN)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, pool.Ping(ctx))
	counter := &countingDB{DB: pool}

	teacherID := uuid.MustParse(probeConfig.Teacher)
	response := overviewAggregateRequest(incidentFixture{}, counter, teacherCtx{ID: teacherID, Role: "teacher"}, testCase.Window)
	summary := decodeOverviewResponse(t, response)

	require.Equal(t, testCase.Expected.Coverage.ReportingStudents, summary.Coverage.ReportingStudents)
	require.Equal(t, testCase.Expected.Coverage.TotalStudents, summary.Coverage.TotalStudents)
	require.Equal(t, testCase.Expected.Coverage.EligibleDevices, summary.Coverage.EligibleDevices)
	require.InDelta(t, testCase.Expected.AverageMS, summary.AverageMS, 1e-6)
	require.Len(t, summary.Categories, len(testCase.Expected.Categories))
	for i, expected := range testCase.Expected.Categories {
		require.Equal(t, expected.ID, summary.Categories[i].ID)
		require.InDelta(t, expected.AverageMS, summary.Categories[i].AverageMS, 1e-6)
		require.InDelta(t, expected.Share, summary.Categories[i].Share, 1e-12)
	}
	queryCount, execs, statements := counter.counts()
	require.Zero(t, execs)
	require.LessOrEqual(t, queryCount, 8)
	for _, statement := range statements {
		require.NotContains(t, statement, "media_activit")
	}
}
