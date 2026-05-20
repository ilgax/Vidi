package api

import (
	"context"
	"os"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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

func TestCheckRemovalDeviceNotFound(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	mock := &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				return &SimpleError{msg: "no rows"}
			},
		},
	}
	db.Pool = mock

	deviceID := uuid.New()
	removed, err := CheckRemoval(context.Background(), deviceID)
	if err == nil {
		t.Error("expected error for device not found")
	}
	if removed {
		t.Error("expected not removed when device not found")
	}
}

func TestCheckRemovalAlreadyRemoved(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	deviceID := uuid.New()
	mock := &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				lastCheckin := dest[0].(*time.Time)
				studentID := dest[1].(*uuid.UUID)
				grace := dest[2].(*int)
				status := dest[3].(*string)
				*lastCheckin = time.Now().Add(-1 * time.Hour)
				*studentID = uuid.New()
				*grace = 30
				*status = "removed"
				return nil
			},
		},
	}
	db.Pool = mock

	removed, err := CheckRemoval(context.Background(), deviceID)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if removed {
		t.Error("expected not removed when already removed")
	}
}

func TestCheckRemovalNotTimedOut(t *testing.T) {
	origPool := db.Pool
	defer func() { db.Pool = origPool }()

	deviceID := uuid.New()
	mock := &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				lastCheckin := dest[0].(*time.Time)
				studentID := dest[1].(*uuid.UUID)
				grace := dest[2].(*int)
				status := dest[3].(*string)
				*lastCheckin = time.Now()
				*studentID = uuid.New()
				*grace = 30
				*status = "active"
				return nil
			},
		},
	}
	db.Pool = mock

	removed, err := CheckRemoval(context.Background(), deviceID)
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
			// QueryRow #1: device info
			func(dest ...any) error {
				lastCheckin := dest[0].(*time.Time)
				sid := dest[1].(*uuid.UUID)
				grace := dest[2].(*int)
				status := dest[3].(*string)
				*lastCheckin = time.Now().Add(-2 * time.Hour)
				*sid = studentID
				*grace = 30
				*status = "active"
				return nil
			},
			// QueryRow #2: BroadcastAlert finds teacher
			func(dest ...any) error {
				tid := dest[0].(*uuid.UUID)
				*tid = teacherID
				return nil
			},
		},
	}
	db.Pool = mock

	removed, err := CheckRemoval(context.Background(), deviceID)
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
			*(dest[0].(*string)) = "true"
			return nil
		},
	}
	db.Pool = mock

	deviceID := uuid.New()
	studentID := uuid.New()
	score, err := ScoreCheckin(context.Background(), deviceID, studentID, nil)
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
				*(dest[0].(*string)) = "false"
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
	score, err := ScoreCheckin(context.Background(), deviceID, studentID, nil)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if score != 0 {
		t.Errorf("expected score 0 with nil IP info, got %d", score)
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
				*(dest[0].(*string)) = "false"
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

	score, err := ScoreCheckin(context.Background(), deviceID, studentID, ipInfo)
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
