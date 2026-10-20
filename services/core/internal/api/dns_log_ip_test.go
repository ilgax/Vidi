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

// installDNSIntelSeams replaces the async enrichment seams with deterministic
// stubs and records when the async pipeline reaches its final step (enrichment).
// Tests must call waitForAsync(nil) before returning so no background
// goroutine outlives the test and races with the next test's seam writes.
func installDNSIntelSeams(t *testing.T, lookup func(context.Context, string) (*intel.IPInfo, error)) *asyncTracker {
	t.Helper()

	oldLookup := intelLookupFunc
	oldRunner := runDNSIntel

	tracker := &asyncTracker{}
	intelLookupFunc = lookup
	runDNSIntel = func(work func()) {
		work()
		tracker.finish()
	}
	t.Cleanup(func() {
		waitForAsync(t, tracker.completed)
		intelLookupFunc = oldLookup
		runDNSIntel = oldRunner
	})
	return tracker
}

type asyncTracker struct {
	mu   sync.Mutex
	done bool
}

func (a *asyncTracker) finish() {
	a.mu.Lock()
	a.done = true
	a.mu.Unlock()
}

func (a *asyncTracker) completed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.done
}

func TestProcessDnsLogEntryPersistsLastIP(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	installDNSIntelSeams(t, func(_ context.Context, _ string) (*intel.IPInfo, error) {
		return nil, errors.New("stub lookup failure")
	})

	var mu sync.Mutex
	ipWrites := []string{}
	lastIPSQL := ""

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
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(sql, "UPDATE devices SET last_ip") {
				lastIPSQL = sql
				if ip, ok := args[0].(string); ok {
					ipWrites = append(ipWrites, ip)
				}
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
			IP:       "176.234.202.218",
		},
		"msg-persist-ip",
	)
	if err != nil {
		t.Fatalf("processDnsLogEntryWithMessageID failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(ipWrites) != 1 {
		t.Fatalf("expected exactly one last_ip write, got %d (%v)", len(ipWrites), ipWrites)
	}
	if ipWrites[0] != "176.234.202.218" {
		t.Fatalf("last_ip = %q, want 176.234.202.218", ipWrites[0])
	}
	if !strings.Contains(lastIPSQL, "UPDATE devices SET last_ip = $1 WHERE id = $2") {
		t.Fatalf("unexpected last_ip SQL: %s", lastIPSQL)
	}
}

func TestProcessDnsLogEntry_IntelligenceFailureStillPersistsLastIP(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	var mu sync.Mutex
	heartbeatMask := false
	asnWrites := 0
	lookupAttempted := false
	captured := ""

	intelLookupFunc = func(ctx context.Context, ip string) (*intel.IPInfo, error) {
		mu.Lock()
		lookupAttempted = true
		captured = ip
		mu.Unlock()
		return nil, errors.New("ipapi.is unreachable")
	}
	defer func() { intelLookupFunc = intel.Lookup }()

	var enrichmentDone asyncTracker
	runDNSIntel = func(work func()) {
		work()
		enrichmentDone.finish()
	}
	defer func() { runDNSIntel = SafeGo }()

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
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(sql, "UPDATE devices SET last_ip") {
				heartbeatMask = args[0].(string) == "176.234.202.218"
			}
			if strings.Contains(sql, "UPDATE devices SET last_asn") {
				asnWrites++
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
			IP:       "176.234.202.218",
		},
		"msg-intel-fail",
	)
	if err != nil {
		t.Fatalf("processDnsLogEntryWithMessageID failed: %v", err)
	}

	waitForAsync(t, enrichmentDone.completed)
	waitForAsync(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return lookupAttempted
	})

	mu.Lock()
	if !heartbeatMask {
		t.Fatal("last_ip was not persisted with the public IP before enrichment")
	}
	if !lookupAttempted {
		t.Fatal("intelligence lookup was not attempted")
	}
	if captured != "176.234.202.218" {
		t.Fatalf("intelligence lookup received IP %q, want 176.234.202.218", captured)
	}
	if asnWrites != 0 {
		t.Fatal("failed enrichment must not write last_asn")
	}
	mu.Unlock()
}

func TestProcessDnsLogEntry_SuccessfulIntelligenceUpdatesASNAndIPType(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	intelLookupFunc = func(_ context.Context, ip string) (*intel.IPInfo, error) {
		return &intel.IPInfo{
			IP:     ip,
			ASN:    "AS12345",
			IPType: "datacenter",
		}, nil
	}
	defer func() { intelLookupFunc = intel.Lookup }()

	var enrichmentDone asyncTracker
	runDNSIntel = func(work func()) {
		work()
		enrichmentDone.finish()
	}
	defer func() { runDNSIntel = SafeGo }()

	var mu sync.Mutex
	asnWrite := map[string]string{}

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
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(sql, "UPDATE devices SET last_asn = $1, last_ip_type = $2") {
				asnWrite["asn"] = args[0].(string)
				asnWrite["type"] = args[1].(string)
			}
			if strings.Contains(sql, "UPDATE devices SET last_dns_at") {
				return pgconn.NewCommandTag("UPDATE 1"), nil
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
			IP:       "176.234.202.218",
		},
		"msg-intel-ok",
	)
	if err != nil {
		t.Fatalf("processDnsLogEntryWithMessageID failed: %v", err)
	}

	waitForAsync(t, enrichmentDone.completed)

	mu.Lock()
	defer mu.Unlock()
	if asnWrite["asn"] != "AS12345" || asnWrite["type"] != "datacenter" {
		t.Fatalf("ASN update = %v, want AS12345/datacenter", asnWrite)
	}
}

func TestProcessDnsLogEntry_NoDataCanEraseExistingLastIP(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	intelLookupFunc = func(_ context.Context, _ string) (*intel.IPInfo, error) {
		return nil, errors.New("stub lookup failure")
	}
	defer func() { intelLookupFunc = intel.Lookup }()

	var enrichmentDone asyncTracker
	runDNSIntel = func(work func()) {
		work()
		enrichmentDone.finish()
	}
	defer func() { runDNSIntel = SafeGo }()

	var mu sync.Mutex
	ipWrites := []string{}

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
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			mu.Lock()
			defer mu.Unlock()
			// Every SQL that updates devices with an IP argument must carry the IP.
			for _, arg := range args {
				if s, ok := arg.(string); ok {
					ipWrites = append(ipWrites, s)
				}
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = nil }()

	// First: a DNS log with the public IP.
	_, err := processDnsLogEntryWithMessageID(
		context.Background(),
		DnsLogRequest{DeviceID: deviceID.String(), Domain: "example.com", IP: "176.234.202.218"},
		"msg-1",
	)
	if err != nil {
		t.Fatalf("first DNS log failed: %v", err)
	}
	waitForAsync(t, enrichmentDone.completed)

	// A second DNS log without any IP data must not emit an IP write at all.
	_, err = processDnsLogEntryWithMessageID(
		context.Background(),
		DnsLogRequest{DeviceID: deviceID.String(), Domain: "example.org"},
		"msg-2",
	)
	if err != nil {
		t.Fatalf("second DNS log failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(ipWrites) != 1 || ipWrites[0] != "176.234.202.218" {
		t.Fatalf("IP writes = %v, want exactly one write of 176.234.202.218", ipWrites)
	}
}

// waitForAsync polls the condition until the async enrichment goroutine has
// completed its final step.
func waitForAsync(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("async enrichment goroutine did not complete in time")
}

func TestProcessDnsLogEntry_UnchangedIPSkipsIntelligence(t *testing.T) {
	deviceID := uuid.New()
	lookups := 0
	intelLookupFunc = func(context.Context, string) (*intel.IPInfo, error) {
		lookups++
		return nil, nil
	}
	defer func() { intelLookupFunc = intel.Lookup }()
	runDNSIntel = func(work func()) { work() }
	defer func() { runDNSIntel = SafeGo }()
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id, platform FROM devices") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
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
			if strings.Contains(sql, "UPDATE devices SET last_ip") {
				return pgconn.NewCommandTag("UPDATE 0"), nil
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = nil }()
	_, err := processDnsLogEntryWithMessageID(context.Background(), DnsLogRequest{DeviceID: deviceID.String(), Domain: "example.com", IP: "176.234.202.218"}, "msg-same-ip")
	if err != nil {
		t.Fatal(err)
	}
	if lookups != 0 {
		t.Fatalf("unchanged IP looked up %d times", lookups)
	}
}
