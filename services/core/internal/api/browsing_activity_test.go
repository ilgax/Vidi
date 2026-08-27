package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestBrowsingActivityMetadataValidationIsConservative(t *testing.T) {
	valid := &BrowsingActivityMetadata{
		Classification:                 "browsing",
		Confidence:                     94,
		ForegroundPackage:              "com.android.chrome",
		ForegroundObservedAtUnixMillis: 1_720_000_000_100,
		RootDomain:                     "reddit.com",
		Site:                           "reddit.com",
		ClusterStartedAtUnixMillis:     1_720_000_000_000,
		DNSQueryCount:                  4,
	}
	if err := validateBrowsingActivityMetadata(valid); err != nil {
		t.Fatalf("valid metadata rejected: %v", err)
	}

	for _, invalid := range []*BrowsingActivityMetadata{
		{Classification: "unknown", Confidence: 100},
		{Classification: "browsing", Confidence: 79, ForegroundPackage: "com.android.chrome"},
		{Classification: "browsing", Confidence: 95, ForegroundPackage: "com instagram"},
		{Classification: "browsing", Confidence: 95, ForegroundPackage: "com.android.chrome", RootDomain: "example.co.uk", Site: "co.uk", DNSQueryCount: 2, ForegroundObservedAtUnixMillis: 1, ClusterStartedAtUnixMillis: 1},
	} {
		if err := validateBrowsingActivityMetadata(invalid); err == nil {
			t.Fatalf("invalid metadata accepted: %+v", invalid)
		}
	}
}

func TestBrowsingActivityUpsertDeduplicatesClusterActivity(t *testing.T) {
	var statements []string
	mock := &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statements = append(statements, sql)
			return pgconn.CommandTag{}, nil
		},
	}
	original := db.Pool
	db.Pool = mock
	defer func() { db.Pool = original }()

	metadata := &BrowsingActivityMetadata{
		Classification:                 "browsing",
		Confidence:                     94,
		ForegroundPackage:              "com.android.chrome",
		ForegroundObservedAtUnixMillis: 1_720_000_000_100,
		RootDomain:                     "reddit.com",
		Site:                           "reddit.com",
		ClusterStartedAtUnixMillis:     1_720_000_000_000,
		DNSQueryCount:                  4,
	}
	if err := upsertBrowsingActivity(context.Background(), uuid.New(), metadata, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if len(statements) != 1 || !strings.Contains(statements[0], "ON CONFLICT (device_id, site, foreground_package, started_at)") ||
		!strings.Contains(statements[0], "GREATEST(browsing_activities.dns_query_count") {
		t.Fatalf("browsing cluster upsert lost its duplicate-event guard: %q", statements)
	}
}
