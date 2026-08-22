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
