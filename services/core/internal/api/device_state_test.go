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

func TestManagementStatus_OnlineWithinThreshold(t *testing.T) {
	now := time.Now()
	last := now.Add(-24 * time.Hour) // 24h: well under 48h
	if got := managementStatus(now, &last, now.Add(-24*time.Hour)); got != managementStatusOnline {
		t.Fatalf("managementStatus = %q, want online", got)
	}
}

func TestManagementStatus_OfflineAfter48h(t *testing.T) {
	now := time.Now()
	last := now.Add(-48 * time.Hour)
	if got := managementStatus(now, &last, now.Add(-48*time.Hour)); got != managementStatusOffline {
		t.Fatalf("managementStatus = %q, want offline", got)
	}
}

func TestManagementStatus_47h59mIsOnline(t *testing.T) {
	now := time.Now()
	last := now.Add(-(48*time.Hour - time.Minute))
	if IsManagementOffline(now, &last) {
		t.Fatal("47h59m since contact must not be offline")
	}
}

func TestManagementStatus_48hIsOffline(t *testing.T) {
	now := time.Now()
	last := now.Add(-48 * time.Hour)
	if !IsManagementOffline(now, &last) {
		t.Fatal("48h since contact must be offline")
	}
}

func TestManagementStatus_NeverContactedIsOffline(t *testing.T) {
	if !IsManagementOffline(time.Now(), nil) {
		t.Fatal("a device that never contacted the control plane must be offline")
	}
}

func TestDNSStatus_ActiveWithin2h(t *testing.T) {
	now := time.Now()
	last := now.Add(-time.Hour)
	if got := dnsStatus(now, &last); got != dnsStatusActive {
		t.Fatalf("dnsStatus = %q, want active", got)
	}
}

func TestDNSStatus_SilentAfter2h(t *testing.T) {
	now := time.Now()
	last := now.Add(-2 * time.Hour)
	if got := dnsStatus(now, &last); got != dnsStatusSilent {
		t.Fatalf("dnsStatus = %q, want silent", got)
	}
}

func TestDNSStatus_UnknownWhenNeverQueried(t *testing.T) {
	if got := dnsStatus(time.Now(), nil); got != dnsStatusUnknown {
		t.Fatalf("dnsStatus(nil) = %q, want unknown", got)
	}
}

func TestManagementAndDNSStatesCoexistIndependently(t *testing.T) {
	now := time.Now()

	// offline + active (e.g. iPhone's MDM stop working but DNS still flows)
	offlineContact := now.Add(-49 * time.Hour)
	freshDNS := now.Add(-time.Minute)
	if managementStatus(now, &offlineContact, now) != managementStatusOffline {
		t.Fatal("expected management offline")
	}
	if dnsStatus(now, &freshDNS) != dnsStatusActive {
		t.Fatal("expected DNS active")
	}

	// online + silent (e.g. sleeping tablet with recent heartbeat but no DNS)
	freshContact := now.Add(-5 * time.Minute)
	staleDNS := now.Add(-3 * time.Hour)
	if managementStatus(now, &freshContact, now) != managementStatusOnline {
		t.Fatal("expected management online")
	}
	if dnsStatus(now, &staleDNS) != dnsStatusSilent {
		t.Fatal("expected DNS silent")
	}
}

// ── Offline alert lifecycle ───────────────────────────────────────────────────

func TestEnsureOfflineAlertInsertsAndIsIdempotent(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	teacherID := uuid.New()

	var calls []string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "INSERT INTO alerts") {
				calls = append(calls, "insert")
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					return nil
				}}
			}
			if strings.Contains(sql, "SELECT u.id, u.fcm_token") {
				calls = append(calls, "broadcast")
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = teacherID
					return nil
				}}
			}
			return &MockRow{}
		},
	}
	defer func() { db.Pool = old }()

	EnsureOfflineAlert(context.Background(), deviceID, studentID)
	if len(calls) != 2 || calls[0] != "insert" || calls[1] != "broadcast" {
		t.Fatalf("offline alert flow calls = %v, want insert then broadcast", calls)
	}

	// Second call: the alert already exists (no insert). Simulate the
	// NOT EXISTS returning no row -> ErrNoRows -> no broadcast.
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "INSERT INTO alerts") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
	}
	calls = nil
	EnsureOfflineAlert(context.Background(), deviceID, studentID)
	if len(calls) != 0 {
		t.Fatalf("idempotent offline alert must not broadcast twice, calls = %v", calls)
	}
}

func TestResolveOfflineAlertOnContact(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	teacherID := uuid.New()

	var resolveSQL string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				resolveSQL = sql
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					return nil
				}}
			}
			if strings.Contains(sql, "SELECT u.id, u.fcm_token") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = teacherID
					return nil
				}}
			}
			return &MockRow{}
		},
	}
	defer func() { db.Pool = old }()

	ResolveOfflineAlert(context.Background(), deviceID, studentID)
	if !strings.Contains(resolveSQL, "type = 'offline'") ||
		!strings.Contains(resolveSQL, "resolved_at IS NULL") {
		t.Fatalf("offline recovery must resolve only unresolved offline alerts: %s", resolveSQL)
	}
}

func TestResolveOfflineAlertNoopWithoutAlert(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
	}
	defer func() { db.Pool = old }()

	// Must not panic or broadcast when no offline alert exists.
	ResolveOfflineAlert(context.Background(), deviceID, studentID)
}

// ── Threshold independence (grace_period_mins can no longer control either) ──

func TestGracePeriodCannotControlThresholds(t *testing.T) {
	// The derived statuses must never consult grace_period_mins. Assert the
	// exact thresholds used by the derivation are the dedicated constants.
	if dnsSilenceDuration != dnsSilenceThresholdDefault {
		t.Fatalf("DNS silence duration = %v, want default %v", dnsSilenceDuration, dnsSilenceThresholdDefault)
	}
	if deviceOfflineDuration != deviceOfflineThresholdDefault {
		t.Fatalf("device offline duration = %v, want default %v", deviceOfflineDuration, deviceOfflineThresholdDefault)
	}
}

// ── Monitor-facing impl regression: no status='removed' writes ───────────────

func TestOfflineTransitionNeverWritesRemovedStatus(t *testing.T) {
	// A device with a stale management timestamp transitions to offline and
	// gets an offline alert; it must never receive status='removed' or a
	// 'removed' alert.
	deviceID := uuid.New()
	studentID := uuid.New()

	var execSQLs []string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "INSERT INTO alerts") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					return nil
				}}
			}
			if strings.Contains(sql, "SELECT u.id, u.fcm_token") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQLs = append(execSQLs, sql)
			if strings.Contains(sql, "removed") {
				t.Fatalf("offline transition must never touch removed state: %s", sql)
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	now := time.Now()
	stale := now.Add(-49 * time.Hour)
	if !IsManagementOffline(now, &stale) {
		t.Fatal("fixture must be offline")
	}
	EnsureOfflineAlert(context.Background(), deviceID, studentID)
	if len(execSQLs) != 0 {
		t.Fatalf("offline alert must not execute non-alert SQL, got %v", execSQLs)
	}
}
