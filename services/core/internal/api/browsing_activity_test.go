package api

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	activityID := 1234
	deviceID := uuid.New()
	startedAt := time.Now().UTC().Truncate(time.Millisecond)
	observedAt := startedAt.Add(3 * time.Second)
	mock := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			statements = append(statements, sql)
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*int) = activityID
				*dest[1].(*uuid.UUID) = deviceID
				*dest[2].(*string) = "reddit.com"
				*dest[3].(*string) = "browsing"
				*dest[4].(*int) = 96
				*dest[5].(*string) = "com.android.chrome"
				*dest[6].(*time.Time) = startedAt
				*dest[7].(*time.Time) = observedAt
				*dest[8].(*int) = 7
				return nil
			}}
		},
	}
	original := db.Pool
	db.Pool = mock
	defer func() { db.Pool = original }()

	metadata := &BrowsingActivityMetadata{
		Classification:                 "browsing",
		Confidence:                     94,
		ForegroundPackage:              "com.android.chrome",
		ForegroundObservedAtUnixMillis: startedAt.Add(-100 * time.Millisecond).UnixMilli(),
		RootDomain:                     "reddit.com",
		Site:                           "reddit.com",
		ClusterStartedAtUnixMillis:     startedAt.UnixMilli(),
		DNSQueryCount:                  4,
	}
	activity, err := upsertBrowsingActivity(context.Background(), deviceID, metadata, observedAt)
	if err != nil {
		t.Fatal(err)
	}
	updatedActivity, err := upsertBrowsingActivity(context.Background(), deviceID, metadata, observedAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if activity.ID != activityID || activity.DeviceID != deviceID || activity.Confidence != 96 ||
		activity.DNSQueryCount != 7 || !activity.LastObservedAt.Equal(observedAt) || updatedActivity.ID != activity.ID {
		t.Fatalf("upsert returned %+v, want authoritative row %d", activity, activityID)
	}
	if len(statements) != 2 || !strings.Contains(statements[0], "ON CONFLICT (device_id, site, foreground_package, started_at)") ||
		!strings.Contains(statements[0], "GREATEST(browsing_activities.dns_query_count") ||
		!strings.Contains(statements[0], "RETURNING id, device_id, site") {
		t.Fatalf("browsing cluster upsert lost its duplicate-event guard: %q", statements)
	}
}

func TestBrowsingOnlyDeliveryPersistsNewClustersWithoutRawDnsRows(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	now := time.Now().UTC()
	teacherID := uuid.New()
	activityRows := 0
	oldHub := GlobalHub
	GlobalHub = NewHub()
	t.Cleanup(func() { GlobalHub = oldHub })
	client := &Client{TeacherID: teacherID.String(), send: make(chan []byte, 8)}
	GlobalHub.Register(client)
	t.Cleanup(func() { GlobalHub.Unregister(client) })
	otherClient := &Client{TeacherID: uuid.New().String(), send: make(chan []byte, 8)}
	GlobalHub.Register(otherClient)
	t.Cleanup(func() { GlobalHub.Unregister(otherClient) })
	mock := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT student_id, platform FROM devices"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					*dest[1].(*string) = "android"
					return nil
				}}
			case strings.Contains(sql, "INSERT INTO browsing_activities"):
				activityRows++
				rowID := 100
				if activityRows == 2 {
					rowID = 101
				}
				if activityRows == 3 {
					if started, ok := args[4].(time.Time); ok && started.Equal(now.Truncate(time.Millisecond)) {
						rowID = 100
					}
				}
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*int) = rowID
					*dest[1].(*uuid.UUID) = deviceID
					*dest[2].(*string) = "reddit.com"
					*dest[3].(*string) = "browsing"
					*dest[4].(*int) = 94
					*dest[5].(*string) = "com.android.chrome"
					*dest[6].(*time.Time) = now
					*dest[7].(*time.Time) = now.Add(3 * time.Second)
					*dest[8].(*int) = 4
					return nil
				}}
			case strings.Contains(sql, "SELECT created_by FROM users"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = teacherID
					return nil
				}}
			default:
				t.Fatalf("unexpected browsing-only query: %s", sql)
				return &MockRow{}
			}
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

	if activityRows != 3 {
		t.Fatalf("browsing upserts = %d, want two clusters plus one idempotent retry", activityRows)
	}
	if len(client.send) != 3 {
		t.Fatalf("browsing activity broadcasts = %d, want one per successful upsert", len(client.send))
	}
	if len(otherClient.send) != 0 {
		t.Fatal("browsing activity was broadcast to a non-owning teacher")
	}
	var payloads []struct {
		Type string `json:"type"`
		Data struct {
			ID                int       `json:"id"`
			DeviceID          string    `json:"device_id"`
			Site              string    `json:"site"`
			Classification    string    `json:"classification"`
			Confidence        int       `json:"confidence"`
			ForegroundPackage string    `json:"foreground_package"`
			StartedAt         time.Time `json:"started_at"`
			LastObservedAt    time.Time `json:"last_observed_at"`
			DNSQueryCount     int       `json:"dns_query_count"`
		} `json:"data"`
	}
	for range 3 {
		var payload struct {
			Type string `json:"type"`
			Data struct {
				ID                int       `json:"id"`
				DeviceID          string    `json:"device_id"`
				Site              string    `json:"site"`
				Classification    string    `json:"classification"`
				Confidence        int       `json:"confidence"`
				ForegroundPackage string    `json:"foreground_package"`
				StartedAt         time.Time `json:"started_at"`
				LastObservedAt    time.Time `json:"last_observed_at"`
				DNSQueryCount     int       `json:"dns_query_count"`
			} `json:"data"`
		}
		if err := json.Unmarshal(<-client.send, &payload); err != nil {
			t.Fatalf("decode browsing activity event: %v", err)
		}
		payloads = append(payloads, payload)
	}
	if got := []int{payloads[0].Data.ID, payloads[1].Data.ID, payloads[2].Data.ID}; !reflect.DeepEqual(got, []int{100, 101, 100}) {
		t.Fatalf("browsing activity IDs = %v, want [100 101 100]", got)
	}
	payload := payloads[0]
	if payload.Type != "browsing_activity" || payload.Data.DeviceID != deviceID.String() ||
		payload.Data.Site != "reddit.com" || payload.Data.Classification != "browsing" ||
		payload.Data.Confidence != 94 || payload.Data.ForegroundPackage != "com.android.chrome" ||
		payload.Data.DNSQueryCount != 4 || payload.Data.StartedAt.IsZero() || payload.Data.LastObservedAt.IsZero() {
		t.Fatalf("unexpected browsing activity event: %+v", payload)
	}
}
