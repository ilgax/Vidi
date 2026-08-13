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

func TestDnsLogRecordsPrivateRelayAttemptAtDNSQueryTime(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	queriedAt := time.Date(2026, 8, 13, 12, 0, 0, 0, time.FixedZone("UTC+3", 3*60*60))
	secondAttempt := queriedAt.Add(time.Minute)
	var attemptTimes []time.Time
	var ipUpdates int

	oldPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT student_id FROM devices"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					return nil
				}}
			case strings.Contains(sql, "INSERT INTO dns_logs"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*int) = 42
					return nil
				}}
			case strings.Contains(sql, "UPDATE alerts SET"):
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices SET last_ip") {
				ipUpdates++
			}
			if strings.Contains(sql, "last_private_relay_attempt_at") {
				attemptTimes = append(attemptTimes, args[0].(time.Time))
				if !strings.Contains(sql, "platform = 'ios'") || !strings.Contains(sql, "GREATEST(COALESCE") {
					t.Errorf("private relay update must be monotonic and iOS-only: %s", sql)
				}
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = oldPool })
	deviceToStudentCache.Delete(deviceID)

	for _, testCase := range []struct {
		domain string
		at     time.Time
	}{
		{domain: "MASK.ICLOUD.COM.", at: queriedAt},
		{domain: "mask-h2.icloud.com", at: secondAttempt},
	} {
		response, err := processDnsLogEntry(context.Background(), DnsLogRequest{
			DeviceID:  deviceID.String(),
			Domain:    testCase.domain,
			QueriedAt: &testCase.at,
			Blocked:   false,
			IP:        "203.0.113.10",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !response.QueriedAt.Equal(testCase.at.UTC()) {
			t.Fatalf("DNS log timestamp = %s, want %s", response.QueriedAt, testCase.at.UTC())
		}
	}
	if len(attemptTimes) != 2 || !attemptTimes[0].Equal(queriedAt.UTC()) || !attemptTimes[1].Equal(secondAttempt.UTC()) {
		t.Fatalf("private relay timestamps = %v, want DNS query times %s and %s", attemptTimes, queriedAt.UTC(), secondAttempt.UTC())
	}
	if ipUpdates != 0 {
		t.Fatalf("private relay attempt must not update IP telemetry or trigger scoring, got %d IP updates", ipUpdates)
	}
}

func TestPrivateRelayAttemptUpdateAllowsAndroidNoOpAndAdvancesLaterAttempt(t *testing.T) {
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
				t.Fatalf("Private Relay detection must not update Android rows: %s", sql)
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

	// UPDATE 0 is the normal Android result; it must not turn an Android DNS
	// event into a persistence failure or incorrectly mark the device.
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
