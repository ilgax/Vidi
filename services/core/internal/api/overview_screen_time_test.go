package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

type overviewParityFixture struct {
	Name     string `json:"name"`
	Timezone string `json:"timezone"`
	Now      string `json:"now"`
	Window   string `json:"window"`
	Scope    struct {
		TotalStudents   int `json:"total_students"`
		EligibleDevices int `json:"eligible_devices"`
		PendingRequests int `json:"pending_requests"`
	} `json:"scope"`
	Students []string `json:"students"`
	Devices  []struct {
		ID        string `json:"id"`
		StudentID string `json:"student_id"`
	} `json:"devices"`
	Reports []struct {
		StudentID string `json:"student_id"`
		DeviceID  string `json:"device_id"`
		Snapshot  struct {
			DayStart          *string  `json:"day_start"`
			CapturedAt        string   `json:"captured_at"`
			TotalForegroundMS *float64 `json:"total_foreground_ms"`
			Entries           []struct {
				PackageName  string   `json:"package_name"`
				AppCategory  *int     `json:"app_category"`
				ForegroundMS *float64 `json:"foreground_ms"`
			} `json:"entries"`
		} `json:"snapshot"`
	} `json:"reports"`
	Expected struct {
		Coverage struct {
			ReportingStudents int `json:"reporting_students"`
			TotalStudents     int `json:"total_students"`
			EligibleDevices   int `json:"eligible_devices"`
		} `json:"coverage"`
		AverageMS  float64 `json:"average_ms"`
		Categories []struct {
			ID        string  `json:"id"`
			AverageMS float64 `json:"average_ms"`
			Share     float64 `json:"share"`
		} `json:"categories"`
	} `json:"expected"`
}

func loadOverviewParityFixture(t *testing.T) []overviewParityFixture {
	t.Helper()
	return loadOverviewParityFixtureFrom(t, "testdata/overview_screen_time_parity.json")
}

func loadOverviewParityFixtureFrom(t *testing.T, path string) []overviewParityFixture {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var document struct {
		Cases []overviewParityFixture `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &document))
	require.NotEmpty(t, document.Cases)
	return document.Cases
}

func overviewParityObservations(t *testing.T, testCase overviewParityFixture) []overviewScreenTimeObservation {
	t.Helper()
	observations := make([]overviewScreenTimeObservation, 0, len(testCase.Reports))
	for _, report := range testCase.Reports {
		captured, err := time.Parse(time.RFC3339, report.Snapshot.CapturedAt)
		require.NoError(t, err)
		observation := overviewScreenTimeObservation{
			StudentID:         report.StudentID,
			DeviceID:          report.DeviceID,
			CapturedAt:        captured,
			TotalForegroundMS: report.Snapshot.TotalForegroundMS,
		}
		if report.Snapshot.DayStart != nil {
			dayStart, err := time.Parse(time.RFC3339, *report.Snapshot.DayStart)
			require.NoError(t, err)
			observation.DayStart = dayStart
		}
		for _, entry := range report.Snapshot.Entries {
			if entry.ForegroundMS == nil {
				continue
			}
			observation.Entries = append(observation.Entries, overviewScreenTimeObservationEntry{
				PackageName:  entry.PackageName,
				AppCategory:  entry.AppCategory,
				ForegroundMS: *entry.ForegroundMS,
			})
		}
		observations = append(observations, observation)
	}
	return observations
}

// TestOverviewScreenTimeParityWithDashboardReference pins the Go aggregation to
// the dashboard's summarizeStudentScreenTime using one shared fixture. Values
// are full-precision doubles, not rounded display strings.
func TestOverviewScreenTimeParityWithDashboardReference(t *testing.T) {
	for _, testCase := range loadOverviewParityFixture(t) {
		t.Run(testCase.Name, func(t *testing.T) {
			location, err := time.LoadLocation(testCase.Timezone)
			require.NoError(t, err)
			now, err := time.Parse(time.RFC3339, testCase.Now)
			require.NoError(t, err)
			summary := summarizeOverviewScreenTime(
				overviewParityObservations(t, testCase),
				location,
				now,
				testCase.Window,
				testCase.Scope.TotalStudents,
				testCase.Scope.EligibleDevices,
				testCase.Scope.PendingRequests,
			)
			require.Equal(t, testCase.Window, summary.Window)
			require.Equal(t, testCase.Timezone, summary.Timezone)
			require.Equal(t, now.UTC(), summary.GeneratedAt.UTC())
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
		})
	}
}

func TestOverviewScreenTimeRejectsUnsupportedWindowBeforeAnyQuery(t *testing.T) {
	queries := 0
	pool := &MockDB{
		QueryRowFunc: func(context.Context, string, ...any) pgx.Row {
			queries++
			return &MockRow{}
		},
		QueryFunc: func(context.Context, string, ...any) (pgx.Rows, error) {
			queries++
			return &MockRows{}, nil
		},
	}
	request := withTeacher(httptest.NewRequest("GET", "/api/teacher/overview/screen-time?window=all", nil), teacherCtx{ID: uuid.New(), Role: "teacher"})
	request = request.WithContext(withDBPool(request.Context(), pool))
	response := httptest.NewRecorder()
	HandleTeacherOverviewScreenTime(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Contains(t, response.Body.String(), "invalid screen-time window")
	require.Zero(t, queries)
}

func TestOverviewScreenTimeReadHandlerStaysReadOnly(t *testing.T) {
	source, err := os.ReadFile("overview_screen_time.go")
	require.NoError(t, err)
	text := string(source)
	for _, forbidden := range []string{
		"sendScreenTimeRequestCommand",
		"sendAndroidCommand",
		"GlobalHub.Broadcast",
		"INSERT INTO",
		"UPDATE screen_time",
		"DELETE FROM",
		"media_activities",
		"media_activity_intervals",
		"media_enrollment_generation",
	} {
		require.NotContains(t, text, forbidden)
	}
}

func TestOverviewScreenTimeMissingWindowDefaultsToToday(t *testing.T) {
	location, err := time.LoadLocation("Europe/Istanbul")
	require.NoError(t, err)
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	summary := summarizeOverviewScreenTime(nil, location, now, "today", 3, 2, 0)
	require.Equal(t, "today", summary.Window)
	require.Zero(t, summary.AverageMS)
	require.Zero(t, summary.Coverage.ReportingStudents)
	require.Equal(t, 3, summary.Coverage.TotalStudents)
	require.Equal(t, 2, summary.Coverage.EligibleDevices)
	require.NotNil(t, summary.Categories)
	require.Empty(t, summary.Categories)
}

func TestOverviewScreenTimeReadFailureIsNotAnEmptySuccess(t *testing.T) {
	pool := &MockDB{
		QueryRowFunc: func(context.Context, string, ...any) pgx.Row {
			return &MockRow{ScanFunc: func(...any) error { return errors.New("database unavailable") }}
		},
	}
	request := withTeacher(httptest.NewRequest("GET", "/api/teacher/overview/screen-time", nil), teacherCtx{ID: uuid.New(), Role: "teacher"})
	request = request.WithContext(withDBPool(request.Context(), pool))
	response := httptest.NewRecorder()
	HandleTeacherOverviewScreenTime(response, request)
	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.NotContains(t, response.Body.String(), `"average_ms"`)
}
