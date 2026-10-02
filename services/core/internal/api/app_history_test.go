package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDiffAppSnapshotsReportsInstallsAndRemovals(t *testing.T) {
	windowStart := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	detected := windowStart.Add(24 * time.Hour)
	installedAt := windowStart.Add(3 * time.Hour)
	previous := map[string]string{"com.kept": "Kept", "com.gone": "Gone"}
	current := []appSnapshotEntry{
		{ID: "com.kept", Name: "Kept renamed"},
		{ID: "com.new", Name: "New", InstalledAt: &installedAt},
	}
	events := diffAppSnapshots(previous, current, windowStart, detected)
	require.Equal(t, []appHistoryEvent{
		{AppID: "com.gone", Name: "Gone", Event: "removed"},
		{AppID: "com.new", Name: "New", Event: "installed", OccurredAt: &installedAt},
	}, events)
}

func TestDiffAppSnapshotsWithNoChangesIsEmpty(t *testing.T) {
	now := time.Now().UTC()
	events := diffAppSnapshots(map[string]string{"a": "A"}, []appSnapshotEntry{{ID: "a", Name: "A"}}, now.Add(-time.Hour), now)
	require.Empty(t, events)
}

func TestPlausibleInstallTimeRejectsTimesOutsideTheWindow(t *testing.T) {
	windowStart := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	detected := windowStart.Add(time.Hour)
	inside := windowStart.Add(30 * time.Minute)
	skewed := windowStart.Add(-5 * time.Minute)
	stale := windowStart.Add(-48 * time.Hour)
	future := detected.Add(time.Hour)
	require.Equal(t, &inside, plausibleInstallTime(&inside, windowStart, detected))
	require.Equal(t, &skewed, plausibleInstallTime(&skewed, windowStart, detected))
	require.Nil(t, plausibleInstallTime(&stale, windowStart, detected))
	require.Nil(t, plausibleInstallTime(&future, windowStart, detected))
	require.Nil(t, plausibleInstallTime(nil, windowStart, detected))
}

func TestNormalizeAppSnapshotDropsInvalidAndDuplicateEntries(t *testing.T) {
	long := make([]rune, appHistoryMaxNameLen+20)
	for i := range long {
		long[i] = 'ş'
	}
	apps := normalizeAppSnapshot([]appSnapshotEntry{
		{ID: "", Name: "No id"},
		{ID: "com.a", Name: ""},
		{ID: "com.a", Name: "Duplicate"},
		{ID: "com.b", Name: string(long)},
		{ID: string(make([]byte, appHistoryMaxIDLen+1)), Name: "Too long"},
	})
	require.Len(t, apps, 2)
	require.Equal(t, "com.a", apps[0].Name)
	require.Len(t, []rune(apps[1].Name), appHistoryMaxNameLen)
}
