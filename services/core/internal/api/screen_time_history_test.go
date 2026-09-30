package api

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"core/internal/db"
)

func TestScreenTimeHistoryPostgres(t *testing.T) {
	url := os.Getenv("SCREEN_TIME_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SCREEN_TIME_TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(url)
	require.NoError(t, err)
	config.MaxConns = 1 // Session-local tables cannot touch application data.
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	old := db.Pool
	db.Pool = pool
	t.Cleanup(func() { db.Pool = old; pool.Close() })
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE screen_time_requests (
        id uuid PRIMARY KEY, device_id uuid, status text, range_start timestamptz,
        captured_at timestamptz, completed_at timestamptz, device_timezone text,
        total_foreground_ms bigint, expires_at timestamptz, failure_code text);
        CREATE TEMP TABLE screen_time_entries (request_id uuid REFERENCES screen_time_requests(id) ON DELETE CASCADE,
        package_name text, app_label text, foreground_ms bigint, app_category integer);
        CREATE TEMP TABLE dev_device_state (device_id uuid PRIMARY KEY, desired jsonb NOT NULL);`)
	require.NoError(t, err)
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Istanbul")
	now := time.Date(2026, time.September, 10, 12, 0, 0, 0, time.UTC)
	device := uuid.New()
	insert := func(owner uuid.UUID, daysAgo int, hours int, status string) uuid.UUID {
		start, err := screenTimeWindowStart("today", now.AddDate(0, 0, -daysAgo))
		require.NoError(t, err)
		captured := start.Add(time.Duration(hours) * time.Hour)
		id := uuid.New()
		_, err = pool.Exec(ctx, `INSERT INTO screen_time_requests VALUES ($1,$2,$3,$4,$5,$5,'Europe/Istanbul',60000,$5,NULL)`, id, owner, status, start, captured)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO screen_time_entries VALUES ($1,'arbitrary.app','App',60000,7)`, id)
		require.NoError(t, err)
		return id
	}
	insert(device, 0, 3, "completed")
	latest := insert(device, 0, 4, "completed")
	insert(device, 1, 4, "completed")
	insert(device, 7, 4, "completed")
	insert(device, 29, 4, "completed")
	insert(device, 32, 4, "completed")
	insert(device, 2, 4, "permission_denied")
	insert(uuid.New(), 0, 4, "completed")
	for window, count := range map[string]int{"today": 1, "7d": 2, "30d": 4} {
		start, err := screenTimeWindowStart(window, now)
		require.NoError(t, err)
		reports, err := readScreenTimeHistory(ctx, device, start, now)
		require.NoError(t, err)
		require.Len(t, reports, count)
		require.Equal(t, latest.String(), reports[len(reports)-1].RequestID)
		require.Equal(t, 7, *reports[0].Entries[0].AppCategory)
		require.NotNil(t, reports[0].DayStart)
	}
	// Stealth mode hides the selected packages from every teacher read,
	// including reports captured before the package was hidden.
	_, err = pool.Exec(ctx, `INSERT INTO screen_time_entries VALUES ($1,'hidden.app','Hidden',30000,1)`, latest)
	require.NoError(t, err)
	packages := func() []string {
		start, err := screenTimeWindowStart("today", now)
		require.NoError(t, err)
		reports, err := readScreenTimeHistory(ctx, device, start, now)
		require.NoError(t, err)
		entries, err := readScreenTimeEntries(ctx, latest)
		require.NoError(t, err)
		require.Len(t, reports[0].Entries, len(entries))
		names := []string{}
		for _, entry := range entries {
			names = append(names, entry.PackageName)
		}
		return names
	}
	require.ElementsMatch(t, []string{"arbitrary.app", "hidden.app"}, packages())
	_, err = pool.Exec(ctx, `INSERT INTO dev_device_state VALUES ($1, '{"dev_mode":false,"bypass_blocking":false,"stealth_mode":false,"hidden_packages":["hidden.app"]}')`, device)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"arbitrary.app", "hidden.app"}, packages()) // Stealth off: nothing hidden.
	_, err = pool.Exec(ctx, `UPDATE dev_device_state SET desired = jsonb_set(desired, '{stealth_mode}', 'true') WHERE device_id = $1`, device)
	require.NoError(t, err)
	require.Equal(t, []string{"arbitrary.app"}, packages())

	require.NoError(t, CleanupScreenTime(ctx, now))
	var kept int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM screen_time_requests WHERE device_id=$1`, device).Scan(&kept))
	require.Equal(t, 5, kept) // 32-day report and old denied result removed.
}
