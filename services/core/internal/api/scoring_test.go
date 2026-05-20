package api

import (
	"context"
	"os"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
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
