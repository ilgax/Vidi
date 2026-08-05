package api

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestEnvIntDefault(t *testing.T) {
	t.Parallel()
	key := "TEST_ENV_INT_DEFAULT_98765"
	_ = os.Unsetenv(key)
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 42)
	if got != 42 {
		t.Errorf("expected 42, got %d", got)
	}
}

func TestEnvIntFromEnv(t *testing.T) {
	t.Parallel()
	key := "TEST_ENV_INT_VALUE_98765"
	if err := os.Setenv(key, "99"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 42)
	if got != 99 {
		t.Errorf("expected 99, got %d", got)
	}
}

func TestEnvIntInvalidValue(t *testing.T) {
	t.Parallel()
	key := "TEST_ENV_INT_INVALID_98765"
	if err := os.Setenv(key, "not-a-number"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 77)
	if got != 77 {
		t.Errorf("expected default 77, got %d", got)
	}
}

func TestEnvIntZero(t *testing.T) {
	t.Parallel()
	key := "TEST_ENV_INT_ZERO_98765"
	if err := os.Setenv(key, "0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 10)
	if got != 0 {
		t.Errorf("expected 0, got %d", got)
	}
}

func TestEnvIntNegative(t *testing.T) {
	t.Parallel()
	key := "TEST_ENV_INT_NEG_98765"
	if err := os.Setenv(key, "-5"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	got := envInt(key, 10)
	if got != -5 {
		t.Errorf("expected -5, got %d", got)
	}
}

func TestScheduleActiveAtNormalWindow(t *testing.T) {
	start := time.Date(1, 1, 1, 9, 0, 0, 0, time.UTC)
	end := time.Date(1, 1, 1, 17, 0, 0, 0, time.UTC)
	monday := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)

	if !scheduleActiveAt(monday, []int32{1}, start, end) {
		t.Fatal("expected Monday noon to be active")
	}
	if scheduleActiveAt(monday, []int32{2}, start, end) {
		t.Fatal("expected a Tuesday-only schedule to be inactive on Monday")
	}
}

func TestScheduleActiveAtOvernightWindowUsesStartDay(t *testing.T) {
	start := time.Date(1, 1, 1, 22, 0, 0, 0, time.UTC)
	end := time.Date(1, 1, 1, 2, 0, 0, 0, time.UTC)
	mondayLate := time.Date(2026, 7, 13, 23, 0, 0, 0, time.UTC)
	tuesdayEarly := time.Date(2026, 7, 14, 1, 0, 0, 0, time.UTC)
	tuesdayLate := time.Date(2026, 7, 14, 23, 0, 0, 0, time.UTC)

	if !scheduleActiveAt(mondayLate, []int32{1}, start, end) {
		t.Fatal("expected the Monday late-night segment to be active")
	}
	if !scheduleActiveAt(tuesdayEarly, []int32{1}, start, end) {
		t.Fatal("expected Tuesday after midnight to remain part of Monday's schedule")
	}
	if scheduleActiveAt(tuesdayLate, []int32{1}, start, end) {
		t.Fatal("expected Tuesday late night to require Tuesday in days_of_week")
	}
}

func TestScheduleActiveAtOvernightWindowEndsInclusively(t *testing.T) {
	start := time.Date(1, 1, 1, 22, 0, 0, 0, time.UTC)
	end := time.Date(1, 1, 1, 2, 0, 0, 0, time.UTC)
	tuesdayEnd := time.Date(2026, 7, 14, 2, 0, 0, 0, time.UTC)
	tuesdayAfter := time.Date(2026, 7, 14, 2, 0, 1, 0, time.UTC)

	if !scheduleActiveAt(tuesdayEnd, []int32{1}, start, end) {
		t.Fatal("expected the overnight end boundary to be active")
	}
	if scheduleActiveAt(tuesdayAfter, []int32{1}, start, end) {
		t.Fatal("expected the schedule to be inactive after its end boundary")
	}
}

func TestCheckRemovalDeviceNotFound(t *testing.T) {
	// Obsolete: CheckRemoval no longer fetches device from DB
}

func TestCheckRemovalAlreadyRemoved(t *testing.T) {
	deviceID := uuid.New()
	removed, err := CheckRemoval(context.Background(), deviceID, time.Now(), uuid.New(), 30, "removed")
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if removed {
		t.Error("expected not removed when already removed")
	}
}

func TestCheckRemovalNotTimedOut(t *testing.T) {
	deviceID := uuid.New()
	removed, err := CheckRemoval(context.Background(), deviceID, time.Now().Add(-10*time.Minute), uuid.New(), 30, "active")
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if removed {
		t.Error("expected not removed when device just checked in")
	}
}

func TestCheckRemovalTimedOut(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	deviceID := uuid.New()
	studentID := uuid.New()
	teacherID := uuid.New()

	mock := &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			// QueryRow #1: BroadcastAlert finds teacher
			func(dest ...any) error {
				tid := dest[0].(*uuid.UUID)
				*tid = teacherID
				return nil
			},
		},
	}
	db.Pool = mock

	removed, err := CheckRemoval(context.Background(), deviceID, time.Now().Add(-40*time.Minute), studentID, 30, "active")
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if !removed {
		t.Error("expected device to be removed after timeout")
	}
}

func TestMustMarshal(t *testing.T) {
	payload := map[string]interface{}{"type": "test", "value": 42}
	got := MustMarshal(payload)
	if string(got) != `{"type":"test","value":42}` {
		t.Errorf("MustMarshal = %s", got)
	}
}

func TestMustMarshalNil(t *testing.T) {
	got := MustMarshal(nil)
	if string(got) != "null" {
		t.Errorf("MustMarshal(nil) = %s, want null", got)
	}
}

func TestScoreCheckinMaintenanceMode(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[0].(*json.RawMessage)) = json.RawMessage("true")
			return nil
		},
	}
	db.Pool = mock

	deviceID := uuid.New()
	studentID := uuid.New()
	score, err := ScoreCheckin(context.Background(), deviceID, studentID, nil, nil)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if score != 0 {
		t.Errorf("expected score 0 in maintenance mode, got %d", score)
	}
}

func TestScoreCheckinNilIPInfo(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	callCount := 0
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			callCount++
			switch callCount {
			case 1: // isMaintenanceMode
				*(dest[0].(*json.RawMessage)) = json.RawMessage("false")
				return nil
			case 2: // hasUnresolvedAlert
				*(dest[0].(*int)) = 0
				return nil
			}
			return nil
		},
		QueryFunc: func(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
			return &MockRows{
				data: [][]any{
					{[]int32{6}, time.Time{}.Add(time.Hour), time.Time{}.Add(2 * time.Hour), "UTC"},
				},
			}, nil
		},
	}
	db.Pool = mock

	deviceID := uuid.New()
	studentID := uuid.New()
	score, err := ScoreCheckin(context.Background(), deviceID, studentID, nil, nil)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if score != 0 {
		t.Errorf("expected score 0 with nil IP info, got %d", score)
	}
}

func TestRecoverSilentDeviceRestoresActiveStatus(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	var statusUpdate string
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statusUpdate = sql
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: func(_ ...any) error { return pgx.ErrNoRows },
	}

	recoverSilentDevice(context.Background(), uuid.New(), uuid.New())
	if !strings.Contains(statusUpdate, "status = 'active'") {
		t.Fatalf("expected silent recovery to restore active status, query: %s", statusUpdate)
	}
}

func TestRecoverVPNDeviceRestoresActiveStatus(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	var statusUpdate string
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statusUpdate = sql
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: func(_ ...any) error { return pgx.ErrNoRows },
	}

	recoverVPNDevice(context.Background(), uuid.New(), uuid.New())
	if !strings.Contains(statusUpdate, "status = 'vpn_suspected'") ||
		!strings.Contains(statusUpdate, "status = 'active'") {
		t.Fatalf("expected VPN recovery to restore active status, query: %s", statusUpdate)
	}
}

func TestScoreCheckinDatacenterAlert(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	callCount := 0
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			callCount++
			switch callCount {
			case 1: // isMaintenanceMode
				*(dest[0].(*json.RawMessage)) = json.RawMessage("false")
				return nil
			case 2: // hasUnresolvedAlert
				*(dest[0].(*int)) = 0
				return nil
			}
			return nil
		},
		QueryFunc: func(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
			return &MockRows{
				data: [][]any{
					{[]int32{6}, time.Time{}.Add(time.Hour), time.Time{}.Add(2 * time.Hour), "UTC"},
				},
			}, nil
		},
	}
	db.Pool = mock

	deviceID := uuid.New()
	studentID := uuid.New()
	ipInfo := &intel.IPInfo{
		IP:      "8.8.8.8",
		IPType:  "datacenter",
		Country: "US",
	}
	oldCountry := expectedCountry
	expectedCountry = "US"
	defer func() { expectedCountry = oldCountry }()

	score, err := ScoreCheckin(context.Background(), deviceID, studentID, ipInfo, nil)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if score < 3 {
		t.Errorf("expected score >= 3 for datacenter, got %d", score)
	}
	if score >= 4 {
		t.Error("expected no alert for score below threshold with same country")
	}
}

func TestAlertInsertSerializesPerDevice(t *testing.T) {
	if !strings.Contains(insertAlertSQL, "pg_advisory_xact_lock") {
		t.Fatal("alert insert must serialize competing inserts for the same device")
	}
	if !strings.Contains(insertAlertSQL, "resolved_at IS NULL") {
		t.Fatal("alert insert must reject a second unresolved alert")
	}
	if strings.Index(insertAlertSQL, "pg_advisory_xact_lock") > strings.Index(insertAlertSQL, "WHERE NOT EXISTS") {
		t.Fatal("device lock must be acquired before checking unresolved alerts")
	}
	if !strings.Contains(insertAlertSQL, "$2::uuid::text") ||
		!strings.Contains(insertAlertSQL, "device_id = $2::uuid") {
		t.Fatal("alert insertion must preserve the device parameter's UUID type")
	}
	if strings.Contains(insertAlertSQL, "$2::text") {
		t.Fatal("device parameter must not be inferred as text")
	}
}
