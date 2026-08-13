package api

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRecordDNSActivityChecksRowsAffected(t *testing.T) {
	deviceID := uuid.New()
	queriedAt := time.Now().UTC()
	activityErr := errors.New("database unavailable")

	tests := []struct {
		name     string
		tag      pgconn.CommandTag
		execErr  error
		wantErr  bool
		wantText string
	}{
		{
			name:    "one row succeeds",
			tag:     pgconn.NewCommandTag("UPDATE 1"),
			wantErr: false,
		},
		{
			name:     "zero rows fails",
			tag:      pgconn.NewCommandTag("UPDATE 0"),
			wantErr:  true,
			wantText: "affected 0 rows",
		},
		{
			name:     "database error fails",
			tag:      pgconn.CommandTag{},
			execErr:  activityErr,
			wantErr:  true,
			wantText: "database unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldPool := db.Pool
			defer func() { db.Pool = oldPool }()

			var sql string
			db.Pool = &MockDB{
				ExecFunc: func(_ context.Context, query string, _ ...any) (pgconn.CommandTag, error) {
					sql = query
					return tt.tag, tt.execErr
				},
			}

			err := recordDNSActivity(context.Background(), deviceID, queriedAt)
			if (err != nil) != tt.wantErr {
				t.Fatalf("recordDNSActivity() error = %v, want error %t", err, tt.wantErr)
			}
			if tt.wantText != "" && (err == nil || !strings.Contains(err.Error(), tt.wantText)) {
				t.Fatalf("recordDNSActivity() error = %v, want text %q", err, tt.wantText)
			}
			if !strings.Contains(sql, "GREATEST(COALESCE(last_dns_at, $1), $1)") {
				t.Fatalf("activity write must be monotonic: %s", sql)
			}
			if strings.Contains(sql, "last_management_checkin") || strings.Contains(sql, "last_checkin") {
				t.Fatalf("activity write must not update management contact: %s", sql)
			}
		})
	}
}

func TestDnsLogDuplicateRetriesActivityAfterInitialFailure(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	messageID := "dns-activity-retry"
	queriedAt := time.Now().UTC()
	logID := 42
	claimAttempts := 0
	activityAttempts := 0
	var activityTimes []time.Time

	oldPool := db.Pool
	defer func() { db.Pool = oldPool }()
	deviceToStudentCache.Delete(deviceID)
	dnsReceiptCleanupMu.Lock()
	oldCleanup := dnsReceiptLastCleanup
	dnsReceiptLastCleanup = time.Now()
	dnsReceiptCleanupMu.Unlock()
	defer func() {
		dnsReceiptCleanupMu.Lock()
		dnsReceiptLastCleanup = oldCleanup
		dnsReceiptCleanupMu.Unlock()
	}()

	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT student_id, platform FROM devices"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					return nil
				}}
			case strings.Contains(sql, "WITH claimed AS"):
				claimAttempts++
				if claimAttempts == 1 {
					return &MockRow{ScanFunc: func(dest ...any) error {
						*dest[0].(*int) = logID
						*dest[1].(*time.Time) = queriedAt
						return nil
					}}
				}
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			case strings.Contains(sql, "FROM dns_log_receipts"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*int) = logID
					*dest[1].(*uuid.UUID) = deviceID
					*dest[2].(*string) = "example.com"
					*dest[3].(*bool) = false
					*dest[4].(*time.Time) = queriedAt
					return nil
				}}
			case strings.Contains(sql, "UPDATE alerts SET"):
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "last_dns_at") {
				activityAttempts++
				activityTimes = append(activityTimes, args[0].(time.Time))
				if activityAttempts == 1 {
					return pgconn.CommandTag{}, errors.New("temporary activity write failure")
				}
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	req := DnsLogRequest{
		DeviceID: deviceID.String(),
		Domain:   "example.com",
	}
	if _, err := processDnsLogEntryWithMessageID(context.Background(), req, messageID); err == nil {
		t.Fatal("first delivery must fail when activity persistence fails")
	}

	resp, err := processDnsLogEntryWithMessageID(context.Background(), req, messageID)
	if err != nil {
		t.Fatalf("retry should repair activity persistence: %v", err)
	}
	if resp.ID != logID || !resp.QueriedAt.Equal(queriedAt) {
		t.Fatalf("retry response = %+v, want stored log %d at %s", resp, logID, queriedAt)
	}
	if activityAttempts != 2 {
		t.Fatalf("activity writes = %d, want initial failure plus retry", activityAttempts)
	}
	for i, activityAt := range activityTimes {
		if !activityAt.Equal(queriedAt) {
			t.Fatalf("activity write %d used %s, want stored queried_at %s", i, activityAt, queriedAt)
		}
	}
}

func TestDnsLogDuplicateDoesNotRepeatBroadcastOrScoring(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	teacherID := uuid.New()
	messageID := "dns-duplicate-side-effects"
	queriedAt := time.Now().UTC()
	claimAttempts := 0
	activityAttempts := 0
	broadcastQueries := 0
	scoreCalls := 0
	var mu sync.Mutex

	oldPool := db.Pool
	oldHub := GlobalHub
	oldLookup := intelLookupFunc
	oldScore := scoreCheckinFunc
	defer func() {
		db.Pool = oldPool
		GlobalHub = oldHub
		intelLookupFunc = oldLookup
		scoreCheckinFunc = oldScore
	}()
	GlobalHub = NewHub()
	deviceToStudentCache.Delete(deviceID)
	dnsReceiptCleanupMu.Lock()
	oldCleanup := dnsReceiptLastCleanup
	dnsReceiptLastCleanup = time.Now()
	dnsReceiptCleanupMu.Unlock()
	defer func() {
		dnsReceiptCleanupMu.Lock()
		dnsReceiptLastCleanup = oldCleanup
		dnsReceiptCleanupMu.Unlock()
	}()

	intelLookupFunc = func(context.Context, string) (*intel.IPInfo, error) { return nil, nil }
	scoreCheckinFunc = func(context.Context, uuid.UUID, uuid.UUID, *intel.IPInfo) (int, error) {
		mu.Lock()
		scoreCalls++
		mu.Unlock()
		return 0, nil
	}

	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT student_id, platform FROM devices"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					return nil
				}}
			case strings.Contains(sql, "WITH claimed AS"):
				claimAttempts++
				if claimAttempts == 1 {
					return &MockRow{ScanFunc: func(dest ...any) error {
						*dest[0].(*int) = 42
						*dest[1].(*time.Time) = queriedAt
						return nil
					}}
				}
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			case strings.Contains(sql, "FROM dns_log_receipts"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*int) = 42
					*dest[1].(*uuid.UUID) = deviceID
					*dest[2].(*string) = "example.com"
					*dest[3].(*bool) = false
					*dest[4].(*time.Time) = queriedAt
					return nil
				}}
			case strings.Contains(sql, "UPDATE alerts SET"):
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			case strings.Contains(sql, "SELECT created_by FROM users"):
				mu.Lock()
				broadcastQueries++
				mu.Unlock()
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = teacherID
					return nil
				}}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "last_dns_at") {
				activityAttempts++
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	req := DnsLogRequest{
		DeviceID: deviceID.String(),
		Domain:   "example.com",
		IP:       "176.234.202.218",
	}
	if _, err := processDnsLogEntryWithMessageID(context.Background(), req, messageID); err != nil {
		t.Fatalf("first delivery failed: %v", err)
	}
	if _, err := processDnsLogEntryWithMessageID(context.Background(), req, messageID); err != nil {
		t.Fatalf("duplicate delivery failed: %v", err)
	}
	waitForAsync(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return scoreCalls == 1
	})

	mu.Lock()
	defer mu.Unlock()
	if activityAttempts != 2 {
		t.Fatalf("activity writes = %d, want one per accepted delivery", activityAttempts)
	}
	if broadcastQueries != 1 {
		t.Fatalf("broadcast lookup count = %d, want only the newly-created delivery", broadcastQueries)
	}
	if scoreCalls != 1 {
		t.Fatalf("score calls = %d, want only the newly-created delivery", scoreCalls)
	}
}
