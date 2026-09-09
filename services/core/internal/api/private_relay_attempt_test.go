package api

import (
	"context"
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

func TestPrivateRelayBootstrapDomainMatchesOnlyExactNames(t *testing.T) {
	for _, testCase := range []struct {
		domain string
		want   bool
	}{
		{domain: "mask.icloud.com", want: true},
		{domain: "mask-h2.icloud.com", want: true},
		{domain: "MASK.ICLOUD.COM.", want: true},
		{domain: "foo.mask.icloud.com", want: false},
		{domain: "gateway.icloud.com", want: false},
		{domain: "apple.com", want: false},
	} {
		if got := isPrivateRelayBootstrapDomain(testCase.domain); got != testCase.want {
			t.Errorf("isPrivateRelayBootstrapDomain(%q) = %t, want %t", testCase.domain, got, testCase.want)
		}
	}
}

func TestDNSLogSeparatesIOSPrivateRelayTelemetryFromDNSHealth(t *testing.T) {
	iosDeviceID := uuid.New()
	androidDeviceID := uuid.New()
	studentID := uuid.New()
	firstAttempt := time.Date(2026, 8, 13, 12, 0, 0, 0, time.FixedZone("UTC+3", 3*60*60))
	secondAttempt := firstAttempt.Add(time.Minute)
	normalIOSQuery := secondAttempt.Add(time.Minute)
	androidBootstrapQuery := normalIOSQuery.Add(time.Minute)

	oldPool := db.Pool
	oldLookup := intelLookupFunc
	oldRunner := runDNSIntel
	db.Pool = nil
	t.Cleanup(func() {
		db.Pool = oldPool
		intelLookupFunc = oldLookup
		runDNSIntel = oldRunner
		deviceToStudentCache.Delete(iosDeviceID)
		deviceToStudentCache.Delete(androidDeviceID)
	})

	// Keep receipt cleanup out of this focused telemetry test.
	dnsReceiptCleanupMu.Lock()
	oldCleanup := dnsReceiptLastCleanup
	dnsReceiptLastCleanup = time.Now()
	dnsReceiptCleanupMu.Unlock()
	t.Cleanup(func() {
		dnsReceiptCleanupMu.Lock()
		dnsReceiptLastCleanup = oldCleanup
		dnsReceiptCleanupMu.Unlock()
	})

	var mu sync.Mutex
	var logID int
	dnsWrites := map[uuid.UUID]int{}
	privateRelayWrites := map[uuid.UUID][]time.Time{}
	ipWrites := map[uuid.UUID]int{}
	silentRecoveries := map[uuid.UUID]int{}
	enrichmentCalls := map[uuid.UUID]int{}
	platforms := map[uuid.UUID]string{iosDeviceID: "ios", androidDeviceID: "android"}

	intelLookupFunc = func(_ context.Context, ip string) (*intel.IPInfo, error) {
		return &intel.IPInfo{IP: ip, ASN: "AS12345", IPType: "residential"}, nil
	}
	runDNSIntel = func(work func()) { work() }

	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT student_id, platform FROM devices"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					deviceID := args[0].(uuid.UUID)
					*dest[0].(*uuid.UUID) = studentID
					*dest[1].(*string) = platforms[deviceID]
					return nil
				}}
			case strings.Contains(sql, "INSERT INTO dns_logs"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					logID++
					*dest[0].(*int) = logID
					return nil
				}}
			case strings.Contains(sql, "UPDATE alerts SET"):
				return &MockRow{ScanFunc: func(_ ...any) error {
					mu.Lock()
					silentRecoveries[args[0].(uuid.UUID)]++
					mu.Unlock()
					return pgx.ErrNoRows
				}}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices SET last_asn") {
				enrichmentCalls[args[2].(uuid.UUID)]++
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case strings.Contains(sql, "last_private_relay_attempt_at"):
				privateRelayWrites[args[1].(uuid.UUID)] = append(privateRelayWrites[args[1].(uuid.UUID)], args[0].(time.Time))
			case strings.Contains(sql, "last_dns_at"):
				dnsWrites[args[1].(uuid.UUID)]++
			case strings.Contains(sql, "UPDATE devices SET last_ip"):
				ipWrites[args[1].(uuid.UUID)]++
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	for _, event := range []struct {
		deviceID uuid.UUID
		domain   string
		queried  time.Time
	}{
		{deviceID: iosDeviceID, domain: "MASK.ICLOUD.COM.", queried: firstAttempt},
		{deviceID: iosDeviceID, domain: "mask-h2.icloud.com", queried: secondAttempt},
		{deviceID: iosDeviceID, domain: "gateway.icloud.com", queried: normalIOSQuery},
		{deviceID: androidDeviceID, domain: "mask.icloud.com", queried: androidBootstrapQuery},
	} {
		response, err := processDnsLogEntry(context.Background(), DnsLogRequest{
			DeviceID:  event.deviceID.String(),
			Domain:    event.domain,
			QueriedAt: &event.queried,
			IP:        "176.234.202.218",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !response.QueriedAt.Equal(event.queried.UTC()) {
			t.Fatalf("DNS log timestamp = %s, want %s", response.QueriedAt, event.queried.UTC())
		}
	}

	waitForAsync(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return enrichmentCalls[iosDeviceID] == 1 && enrichmentCalls[androidDeviceID] == 1
	})

	mu.Lock()
	defer mu.Unlock()
	if got := privateRelayWrites[iosDeviceID]; len(got) != 2 || !got[0].Equal(firstAttempt.UTC()) || !got[1].Equal(secondAttempt.UTC()) {
		t.Fatalf("iOS Private Relay timestamps = %v, want DNS query times %s and %s", got, firstAttempt.UTC(), secondAttempt.UTC())
	}
	if len(privateRelayWrites[androidDeviceID]) != 0 {
		t.Fatalf("Android bootstrap query must not record a Private Relay attempt: %v", privateRelayWrites[androidDeviceID])
	}
	if dnsWrites[iosDeviceID] != 1 || silentRecoveries[iosDeviceID] != 0 {
		t.Fatalf("only ordinary iOS DNS must affect DNS health, writes=%d recoveries=%d", dnsWrites[iosDeviceID], silentRecoveries[iosDeviceID])
	}
	if ipWrites[iosDeviceID] != 1 || enrichmentCalls[iosDeviceID] != 1 {
		t.Fatalf("only ordinary iOS DNS must affect IP telemetry, IP writes=%d enrichments=%d", ipWrites[iosDeviceID], enrichmentCalls[iosDeviceID])
	}
	if dnsWrites[androidDeviceID] != 1 || silentRecoveries[androidDeviceID] != 0 {
		t.Fatalf("Android bootstrap query must retain normal DNS health handling, writes=%d recoveries=%d", dnsWrites[androidDeviceID], silentRecoveries[androidDeviceID])
	}
	if ipWrites[androidDeviceID] != 1 || enrichmentCalls[androidDeviceID] != 1 {
		t.Fatalf("Android bootstrap query must retain IP telemetry, IP writes=%d enrichments=%d", ipWrites[androidDeviceID], enrichmentCalls[androidDeviceID])
	}
}

func TestDNSLogPrivateRelayRetryIsIdempotent(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	messageID := "private-relay-retry"
	queriedAt := time.Date(2026, 8, 13, 9, 0, 0, 0, time.UTC)
	claims := 0
	privateWrites := []time.Time{}
	dnsWrites := 0
	silentRecoveries := 0
	ipWrites := 0

	oldPool := db.Pool
	db.Pool = nil
	t.Cleanup(func() {
		db.Pool = oldPool
		deviceToStudentCache.Delete(deviceID)
	})
	dnsReceiptCleanupMu.Lock()
	oldCleanup := dnsReceiptLastCleanup
	dnsReceiptLastCleanup = time.Now()
	dnsReceiptCleanupMu.Unlock()
	t.Cleanup(func() {
		dnsReceiptCleanupMu.Lock()
		dnsReceiptLastCleanup = oldCleanup
		dnsReceiptCleanupMu.Unlock()
	})

	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT student_id, platform FROM devices"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					*dest[1].(*string) = "ios"
					return nil
				}}
			case strings.Contains(sql, "WITH claimed AS"):
				claims++
				if claims == 1 {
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
					*dest[2].(*string) = "mask.icloud.com"
					*dest[3].(*bool) = false
					*dest[4].(*time.Time) = queriedAt
					return nil
				}}
			case strings.Contains(sql, "UPDATE alerts SET"):
				silentRecoveries++
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			switch {
			case strings.Contains(sql, "last_private_relay_attempt_at"):
				privateWrites = append(privateWrites, args[0].(time.Time))
			case strings.Contains(sql, "last_dns_at"):
				dnsWrites++
			case strings.Contains(sql, "UPDATE devices SET last_ip"):
				ipWrites++
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	req := DnsLogRequest{DeviceID: deviceID.String(), Domain: "mask.icloud.com", QueriedAt: &queriedAt, IP: "176.234.202.218"}
	for i := 0; i < 2; i++ {
		response, err := processDnsLogEntryWithMessageID(context.Background(), req, messageID)
		if err != nil {
			t.Fatal(err)
		}
		if response.ID != 42 || !response.QueriedAt.Equal(queriedAt) {
			t.Fatalf("retry response = %+v, want log 42 at %s", response, queriedAt)
		}
	}

	if claims != 2 {
		t.Fatalf("receipt claims = %d, want one creation attempt and one duplicate lookup", claims)
	}
	if len(privateWrites) != 2 || !privateWrites[0].Equal(queriedAt) || !privateWrites[1].Equal(queriedAt) {
		t.Fatalf("Private Relay retry timestamps = %v, want two idempotent writes at %s", privateWrites, queriedAt)
	}
	if dnsWrites != 0 || silentRecoveries != 0 || ipWrites != 0 {
		t.Fatalf("Private Relay retry must not affect DNS health or IP telemetry: dns=%d recoveries=%d ip=%d", dnsWrites, silentRecoveries, ipWrites)
	}
}

func TestPrivateRelayAttemptUpdateAdvancesTimestampMonotonically(t *testing.T) {
	deviceID := uuid.New()
	first := time.Date(2026, 8, 13, 9, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	androidAttempt := second.Add(time.Hour)

	oldPool := db.Pool
	var attempts []time.Time
	var lastIOSAttempt time.Time
	iosDevice := true
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if !strings.Contains(sql, "last_private_relay_attempt_at") {
				t.Fatalf("unexpected query: %s", sql)
			}
			attempts = append(attempts, args[0].(time.Time))
			if !strings.Contains(sql, "platform = 'ios'") {
				t.Fatalf("Private Relay update must be iOS-only: %s", sql)
			}
			if !iosDevice {
				return pgconn.NewCommandTag("UPDATE 0"), nil
			}
			attemptedAt := args[0].(time.Time)
			if attemptedAt.After(lastIOSAttempt) {
				lastIOSAttempt = attemptedAt
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = oldPool })

	if err := recordPrivateRelayAttempt(context.Background(), deviceID, first); err != nil {
		t.Fatal(err)
	}
	if err := recordPrivateRelayAttempt(context.Background(), deviceID, second); err != nil {
		t.Fatal(err)
	}
	if !lastIOSAttempt.Equal(second) {
		t.Fatalf("later iOS attempt did not advance timestamp: %s", lastIOSAttempt)
	}

	// UPDATE 0 is the defensive SQL result for a non-iOS row. The normal DNS
	// flow avoids this call for Android altogether, but it must remain harmless.
	iosDevice = false
	if err := recordPrivateRelayAttempt(context.Background(), deviceID, androidAttempt); err != nil {
		t.Fatal(err)
	}
	if !lastIOSAttempt.Equal(second) {
		t.Fatalf("Android attempt changed iOS timestamp to %s", lastIOSAttempt)
	}
	if len(attempts) != 3 || !attempts[0].Equal(first) || !attempts[1].Equal(second) || !attempts[2].Equal(androidAttempt) {
		t.Fatalf("private relay attempts = %v, want sequential attempt timestamps", attempts)
	}
}
