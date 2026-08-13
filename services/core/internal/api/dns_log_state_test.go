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

// installDNSContactSeams records every device UPDATE emitted by a DNS log
// without driving the real ipapi.is HTTP client. The optional wait ensures
// async enrichment goroutines finish when the request carried an IP.
func installDNSContactSeams(t *testing.T) *dnsContactTracker {
	t.Helper()

	oldLookup := intelLookupFunc
	oldScore := scoreCheckinFunc

	tracker := &dnsContactTracker{}
	intelLookupFunc = func(_ context.Context, _ string) (*intel.IPInfo, error) {
		return nil, nil
	}
	scoreCheckinFunc = func(context.Context, uuid.UUID, uuid.UUID, *intel.IPInfo) (int, error) {
		tracker.doneMark()
		return 0, nil
	}
	t.Cleanup(func() {
		if tracker.triggered() {
			waitForAsync(t, tracker.done)
		}
		intelLookupFunc = oldLookup
		scoreCheckinFunc = oldScore
	})
	return tracker
}

type dnsContactTracker struct {
	mu       sync.Mutex
	started  bool
	finished bool
}

func (c *dnsContactTracker) doneMark() {
	c.mu.Lock()
	c.started = true
	c.finished = true
	c.mu.Unlock()
}

func (c *dnsContactTracker) triggered() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.started
}

func (c *dnsContactTracker) done() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.finished
}

// DNS traffic must refresh last_dns_at and must NEVER touch the management
// contact timestamp (last_management_checkin or the deprecated last_checkin).
func TestDnsLogUpdatesDNSActivityNotManagementContact(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	installDNSContactSeams(t)

	var mu sync.Mutex
	var sqls []string
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id, platform FROM devices") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					return nil
				}}
			}
			if strings.Contains(sql, "WITH claimed AS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*int) = 42
					*dest[1].(*time.Time) = time.Now().UTC()
					return nil
				}}
			}
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			mu.Lock()
			defer mu.Unlock()
			sqls = append(sqls, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = nil }()

	_, err := processDnsLogEntryWithMessageID(
		context.Background(),
		DnsLogRequest{
			DeviceID: deviceID.String(),
			Domain:   "example.com",
			Blocked:  false,
			IP:       "",
		},
		"msg-dns-activity",
	)
	if err != nil {
		t.Fatalf("processDnsLogEntryWithMessageID failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	var sawDNSWrite, sawManagementWrite bool
	for _, sql := range sqls {
		if strings.Contains(sql, "UPDATE devices SET last_dns_at") {
			sawDNSWrite = true
		}
		if strings.Contains(sql, "last_management_checkin") || strings.Contains(sql, "last_checkin") {
			sawManagementWrite = true
		}
	}
	if !sawDNSWrite {
		t.Fatalf("DNS log must update last_dns_at, got SQLs: %v", sqls)
	}
	if sawManagementWrite {
		t.Fatalf("DNS traffic must never refresh management contact, got SQLs: %v", sqls)
	}
}

// DNS activity must be recorded even when the IP field is absent: the
// activity timestamp is not gated on IP data or enrichment.
func TestDnsLogRecordsActivityWithoutIP(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	installDNSContactSeams(t)

	var dnsWrites int
	var mu sync.Mutex
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id, platform FROM devices") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					return nil
				}}
			}
			if strings.Contains(sql, "WITH claimed AS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*int) = 42
					*dest[1].(*time.Time) = time.Now().UTC()
					return nil
				}}
			}
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(sql, "UPDATE devices SET last_dns_at") {
				dnsWrites++
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = nil }()

	_, err := processDnsLogEntryWithMessageID(
		context.Background(),
		DnsLogRequest{
			DeviceID: deviceID.String(),
			Domain:   "example.com",
			Blocked:  false,
		},
		"msg-dns-activity-no-ip",
	)
	if err != nil {
		t.Fatalf("processDnsLogEntryWithMessageID failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if dnsWrites != 1 {
		t.Fatalf("expected exactly one last_dns_at write without an IP, got %d", dnsWrites)
	}
}
