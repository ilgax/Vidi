package api

import (
	"encoding/json"
	"testing"
	"time"
)

func TestScreenTimeSnapshotResponseIncludesServerCompletionTime(t *testing.T) {
	capturedAt := time.Date(2026, time.August, 22, 15, 0, 0, 0, time.UTC)
	completedAt := capturedAt.Add(30 * time.Second)
	payload, err := json.Marshal(screenTimeSnapshotResponse{
		RequestID:         "request-1",
		CapturedAt:        capturedAt,
		CompletedAt:       completedAt,
		TotalForegroundMS: 1_000,
		Entries:           []screenTimeEntryResponse{},
	})
	if err != nil {
		t.Fatal(err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if got, want := decoded["completed_at"], completedAt.Format(time.RFC3339); got != want {
		t.Fatalf("completed_at = %v, want %s", got, want)
	}
}

func TestScreenTimeAppCategoryMetadata(t *testing.T) {
	for _, value := range []int{-1, 0, 4, 8, 255, 256} {
		if got := validScreenTimeAppCategory(&value); got != (value >= 0 && value <= 255) {
			t.Fatalf("category %d validity = %v", value, got)
		}
	}
	var legacy screenTimeCheckinEntry
	if err := json.Unmarshal([]byte(`{"package_name":"unlisted.app","foreground_ms":1000}`), &legacy); err != nil || legacy.AppCategory != nil {
		t.Fatalf("legacy entry: %+v, %v", legacy, err)
	}
	if !validScreenTimeAppCategory(legacy.AppCategory) {
		t.Fatal("legacy reports must remain supported")
	}
	var entry screenTimeCheckinEntry
	if err := json.Unmarshal([]byte(`{"package_name":"unlisted.app","foreground_ms":1000,"app_category":7}`), &entry); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(screenTimeEntryResponse{PackageName: entry.PackageName, ForegroundMS: entry.ForegroundMS, AppCategory: entry.AppCategory})
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(encoded, &result); err != nil || result["app_category"] != float64(7) {
		t.Fatalf("category not preserved in response: %s (%v)", encoded, err)
	}
}

func TestScreenTimeWindowUsesSchoolCalendarAcrossDST(t *testing.T) {
	t.Setenv("SCHOOL_TIMEZONE", "America/New_York")
	now := time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC)
	for window, want := range map[string]string{"today": "2026-03-10T04:00:00Z", "7d": "2026-03-04T05:00:00Z", "30d": "2026-02-09T05:00:00Z"} {
		got, err := screenTimeWindowStart(window, now)
		if err != nil || got.Format(time.RFC3339) != want {
			t.Fatalf("%s = %s, %v; want %s", window, got, err, want)
		}
	}
	if _, err := screenTimeWindowStart("all", now); err == nil {
		t.Fatal("invalid window accepted")
	}
}
