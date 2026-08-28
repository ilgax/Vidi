package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestCleanupBrowsingActivitiesUsesThirtyDayCutoff(t *testing.T) {
	old := db.Pool
	defer func() { db.Pool = old }()

	var statement string
	var cutoff time.Time
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			statement = sql
			if len(args) != 1 {
				t.Fatalf("cleanup args = %d, want 1", len(args))
			}
			var ok bool
			cutoff, ok = args[0].(time.Time)
			if !ok {
				t.Fatalf("cleanup cutoff type = %T, want time.Time", args[0])
			}
			return pgconn.NewCommandTag("DELETE 3"), nil
		},
	}

	now := time.Date(2026, time.August, 28, 12, 0, 0, 0, time.FixedZone("UTC+3", 3*60*60))
	if err := CleanupBrowsingActivities(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statement, "DELETE FROM browsing_activities") ||
		!strings.Contains(statement, "started_at < $1") {
		t.Fatalf("unexpected browsing cleanup SQL: %q", statement)
	}
	expected := now.UTC().Add(-30 * 24 * time.Hour)
	if !cutoff.Equal(expected) {
		t.Fatalf("cleanup cutoff = %s, want %s", cutoff, expected)
	}
}
