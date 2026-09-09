package api

import (
	"os"
	"testing"
	"time"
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
