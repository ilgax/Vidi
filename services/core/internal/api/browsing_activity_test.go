package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestBrowsingActivityMetadataValidationIsConservative(t *testing.T) {
	now := time.Now().UTC()
	valid := &BrowsingActivityMetadata{
		Classification:                 "browsing",
		Confidence:                     94,
		ForegroundPackage:              "com.android.chrome",
		ForegroundObservedAtUnixMillis: now.Add(-100 * time.Millisecond).UnixMilli(),
		RootDomain:                     "reddit.com",
		Site:                           "reddit.com",
		ClusterStartedAtUnixMillis:     now.UnixMilli(),
		DNSQueryCount:                  4,
	}
	if err := validateBrowsingActivityMetadata(valid, now); err != nil {
		t.Fatalf("valid metadata rejected: %v", err)
	}

	for _, invalid := range []*BrowsingActivityMetadata{
		{Classification: "unknown", Confidence: 100},
		{Classification: "browsing", Confidence: 79, ForegroundPackage: "com.android.chrome"},
		{Classification: "browsing", Confidence: 95, ForegroundPackage: "com instagram"},
		{Classification: "browsing", Confidence: 95, ForegroundPackage: "com.android.chrome", RootDomain: "example.co.uk", Site: "co.uk", DNSQueryCount: 2, ForegroundObservedAtUnixMillis: 1, ClusterStartedAtUnixMillis: 1},
	} {
		if err := validateBrowsingActivityMetadata(invalid, now); err == nil {
			t.Fatalf("invalid metadata accepted: %+v", invalid)
		}
	}
}

func TestBrowsingActivityMetadataRejectsAbsurdTimestamps(t *testing.T) {
	now := time.Now().UTC()
	valid := func(foregroundAt, clusterAt time.Time) *BrowsingActivityMetadata {
		return &BrowsingActivityMetadata{
			Classification:                 "browsing",
			Confidence:                     94,
			ForegroundPackage:              "com.android.chrome",
			ForegroundObservedAtUnixMillis: foregroundAt.UnixMilli(),
			RootDomain:                     "reddit.com",
			Site:                           "reddit.com",
			ClusterStartedAtUnixMillis:     clusterAt.UnixMilli(),
			DNSQueryCount:                  4,
		}
	}
	for _, metadata := range []*BrowsingActivityMetadata{
		valid(now.Add(11*time.Minute), now),
		valid(now, now.Add(11*time.Minute)),
		valid(now.Add(-time.Minute), now),
		valid(now.Add(-25*time.Hour), now.Add(-25*time.Hour)),
	} {
		if err := validateBrowsingActivityMetadata(metadata, now); err == nil {
			t.Fatalf("absurd browsing timestamp accepted: %+v", metadata)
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
		ForegroundObservedAtUnixMillis: time.Now().Add(-100 * time.Millisecond).UnixMilli(),
		RootDomain:                     "reddit.com",
		Site:                           "reddit.com",
		ClusterStartedAtUnixMillis:     time.Now().UnixMilli(),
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

func TestBrowsingOnlyDeliveryPersistsNewClustersWithoutRawDnsRows(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	now := time.Now().UTC()
	var statements []string
	mock := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if !strings.Contains(sql, "SELECT student_id, platform FROM devices") {
				t.Fatalf("unexpected browsing-only query: %s", sql)
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = studentID
				*dest[1].(*string) = "android"
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statements = append(statements, sql)
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	original := db.Pool
	db.Pool = mock
	defer func() { db.Pool = original }()
	deviceToStudentCache.Delete(deviceID)
	defer deviceToStudentCache.Delete(deviceID)

	requestFor := func(startedAt time.Time) DnsLogRequest {
		return DnsLogRequest{
			DeviceID:     deviceID.String(),
			Domain:       "reddit.com",
			BrowsingOnly: true,
			Browsing: &BrowsingActivityMetadata{
				Classification:                 "browsing",
				Confidence:                     94,
				ForegroundPackage:              "com.android.chrome",
				ForegroundObservedAtUnixMillis: startedAt.Add(-100 * time.Millisecond).UnixMilli(),
				RootDomain:                     "reddit.com",
				Site:                           "reddit.com",
				ClusterStartedAtUnixMillis:     startedAt.UnixMilli(),
				DNSQueryCount:                  4,
			},
		}
	}

	// These represent two independently classified visits inside the raw DNS
	// five-minute dedup window. Each must reach Core's browsing upsert.
	if _, err := processDnsLogEntryWithMessageID(context.Background(), requestFor(now), "browse-1"); err != nil {
		t.Fatalf("first browsing-only delivery failed: %v", err)
	}
	if _, err := processDnsLogEntryWithMessageID(context.Background(), requestFor(now.Add(2*time.Minute)), "browse-2"); err != nil {
		t.Fatalf("second browsing-only delivery failed: %v", err)
	}
	// A stream retransmission of the same cluster is another idempotent upsert,
	// never a raw DNS insert or a distinct browsing row.
	if _, err := processDnsLogEntryWithMessageID(context.Background(), requestFor(now), "browse-1-retry"); err != nil {
		t.Fatalf("browsing-only retry failed: %v", err)
	}

	if len(statements) != 3 {
		t.Fatalf("browsing upserts = %d, want two clusters plus one idempotent retry", len(statements))
	}
	for _, statement := range statements {
		if strings.Contains(statement, "INSERT INTO dns_logs") ||
			!strings.Contains(statement, "INSERT INTO browsing_activities") ||
			!strings.Contains(statement, "ON CONFLICT (device_id, site, foreground_package, started_at)") {
			t.Fatalf("browsing-only delivery did not use idempotent activity upsert: %s", statement)
		}
	}
}
