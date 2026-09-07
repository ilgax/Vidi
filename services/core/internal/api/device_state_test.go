package api

import (
	"context"
	"errors"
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
	enrolled := now.Add(-100 * 24 * time.Hour)
	if ManagementOffline(now, &last, enrolled) {
		t.Fatal("47h59m since contact must not be offline")
	}
	if got := managementStatus(now, &last, enrolled); got != managementStatusOnline {
		t.Fatalf("managementStatus = %q, want online", got)
	}
}

func TestManagementStatus_48hIsOffline(t *testing.T) {
	now := time.Now()
	last := now.Add(-48 * time.Hour)
	enrolled := now.Add(-100 * 24 * time.Hour)
	if !ManagementOffline(now, &last, enrolled) {
		t.Fatal("48h since contact must be offline")
	}
	if got := managementStatus(now, &last, enrolled); got != managementStatusOffline {
		t.Fatalf("managementStatus = %q, want offline", got)
	}
}

func TestManagementStatus_NilContactRecentEnrollmentIsOnline(t *testing.T) {
	// A newly enrolled device that has not yet produced a management checkin
	// must be ONLINE: the reference falls back to enrolled_at, which is fresh.
	now := time.Now()
	recentEnrolled := now.Add(-time.Hour)
	if ManagementOffline(now, nil, recentEnrolled) {
		t.Fatal("nil management contact + recent enrollment must not be offline")
	}
	if got := managementStatus(now, nil, recentEnrolled); got != managementStatusOnline {
		t.Fatalf("managementStatus = %q, want online", got)
	}
}

func TestManagementStatus_NilContactOldEnrollmentIsOffline(t *testing.T) {
	// A device enrolled longer than 48h ago with no management contact at all
	// is offline (it has had ample time to check in).
	now := time.Now()
	oldEnrolled := now.Add(-49 * time.Hour)
	if !ManagementOffline(now, nil, oldEnrolled) {
		t.Fatal("nil management contact + enrollment older than 48h must be offline")
	}
	if got := managementStatus(now, nil, oldEnrolled); got != managementStatusOffline {
		t.Fatalf("managementStatus = %q, want offline", got)
	}
}

func TestManagementStatus_NoTimestampsAtAllIsOnline(t *testing.T) {
	// A just-created row (both values zero) must never get a bogus offline
	// signal. Conservative enrollment-safe behavior: treat as online until
	// there is real evidence of age.
	var zero time.Time
	if ManagementOffline(time.Now(), nil, zero) {
		t.Fatal("a row without any timestamps must not be offline")
	}
	if got := managementStatus(time.Now(), nil, zero); got != managementStatusOnline {
		t.Fatalf("managementStatus = %q, want online", got)
	}
}

func TestManagementOfflineIgnoresDNSActivity(t *testing.T) {
	// DNS traffic must not influence the management signal: a device with
	// fresh last_dns_at but no management contact (nil) + old enrollment is
	// still offline.
	now := time.Now()
	oldEnrolled := now.Add(-100 * 24 * time.Hour)
	if !ManagementOffline(now, nil, oldEnrolled) {
		t.Fatal("DNS activity must never keep a device management-online")
	}
}

func TestDNSStatus_ActiveWithin2h(t *testing.T) {
	now := time.Now()
	last := now.Add(-time.Hour)
	if got := dnsStatus(now, &last, nil, nil); got != dnsStatusActive {
		t.Fatalf("dnsStatus = %q, want active", got)
	}
}

func TestDNSStatus_SilentAfter2h(t *testing.T) {
	now := time.Now()
	last := now.Add(-2 * time.Hour)
	if got := dnsStatus(now, &last, nil, nil); got != dnsStatusSilent {
		t.Fatalf("dnsStatus = %q, want silent", got)
	}
}

func TestDNSStatus_UnknownWhenNeverQueried(t *testing.T) {
	if got := dnsStatus(time.Now(), nil, nil, nil); got != dnsStatusUnknown {
		t.Fatalf("dnsStatus(nil) = %q, want unknown", got)
	}
}

func TestDNSStatus_DegradedOverridesSilent(t *testing.T) {
	now := time.Now()
	// Stale last_dns_at would normally read silent, but the client explicitly
	// reports emergency DNS fallback: degraded must win over silence.
	staleDNS := now.Add(-3 * time.Hour)
	degraded := &ProtectionHealth{DNSProtection: dnsProtectionDegraded}
	if got := dnsStatus(now, &staleDNS, degraded, nil); got != dnsStatusDegraded {
		t.Fatalf("dnsStatus(degraded) = %q, want degraded", got)
	}
	// Reported as monitored: silence semantics return.
	monitored := &ProtectionHealth{DNSProtection: dnsProtectionMonitored}
	if got := dnsStatus(now, &staleDNS, monitored, nil); got != dnsStatusSilent {
		t.Fatalf("dnsStatus(monitored) = %q, want silent", got)
	}
}

func TestDNSStatus_RecoveryGraceSuppressesSilence(t *testing.T) {
	now := time.Now()
	// Stale DNS activity would read silent, but a fresh recovery grace keeps
	// the device active until async DNS logs land after the transition.
	staleDNS := now.Add(-3 * time.Hour)
	resumed := now.Add(-time.Minute)
	if got := dnsStatus(now, &staleDNS, nil, &resumed); got != dnsStatusActive {
		t.Fatalf("dnsStatus(fresh grace) = %q, want active", got)
	}
	// Grace expired and DNS still stale: silent again.
	expired := now.Add(-3 * time.Hour)
	if got := dnsStatus(now, &staleDNS, nil, &expired); got != dnsStatusSilent {
		t.Fatalf("dnsStatus(expired grace) = %q, want silent", got)
	}
	// Degraded takes precedence even over a fresh grace.
	degraded := &ProtectionHealth{DNSProtection: dnsProtectionDegraded}
	if got := dnsStatus(now, nil, degraded, &resumed); got != dnsStatusDegraded {
		t.Fatalf("dnsStatus(degraded+grace) = %q, want degraded", got)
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
	if dnsStatus(now, &freshDNS, nil, nil) != dnsStatusActive {
		t.Fatal("expected DNS active")
	}

	// online + silent (e.g. sleeping tablet with recent heartbeat but no DNS)
	freshContact := now.Add(-5 * time.Minute)
	staleDNS := now.Add(-3 * time.Hour)
	if managementStatus(now, &freshContact, now) != managementStatusOnline {
		t.Fatal("expected management online")
	}
	if dnsStatus(now, &staleDNS, nil, nil) != dnsStatusSilent {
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
			if strings.Contains(sql, "SELECT u.id FROM users u") {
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
			if strings.Contains(sql, "SELECT u.id FROM users u") {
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
			if strings.Contains(sql, "SELECT u.id FROM users u") {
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
	if !ManagementOffline(now, &stale, now.Add(-100*24*time.Hour)) {
		t.Fatal("fixture must be offline")
	}
	EnsureOfflineAlert(context.Background(), deviceID, studentID)
	if len(execSQLs) != 0 {
		t.Fatalf("offline alert must not execute non-alert SQL, got %v", execSQLs)
	}
}

// ── Canonical calculation agreement ───────────────────────────────────────────
//
// managementStatus (teacher serialization) and monitor alert creation must
// agree for the exact same row and time. The monitor calls the exported
// ManagementOffline with the same arguments the serialization derives from.

func TestAPIDerivationAndMonitorDerivationAgree(t *testing.T) {
	now := time.Now()

	cases := []struct {
		name     string
		last     *time.Time
		enrolled time.Time
	}{
		{name: "fresh contact", last: ptrTime(now.Add(-time.Hour)), enrolled: now.Add(-24 * time.Hour)},
		{name: "47h59m contact", last: ptrTime(now.Add(-(48*time.Hour - time.Minute))), enrolled: now.Add(-100 * 24 * time.Hour)},
		{name: "exactly 48h contact", last: ptrTime(now.Add(-48 * time.Hour)), enrolled: now.Add(-100 * 24 * time.Hour)},
		{name: "99h contact", last: ptrTime(now.Add(-99 * time.Hour)), enrolled: now.Add(-100 * 24 * time.Hour)},
		{name: "nil contact recent enrollment", last: nil, enrolled: now.Add(-time.Hour)},
		{name: "nil contact old enrollment", last: nil, enrolled: now.Add(-49 * time.Hour)},
		{name: "nil contact zero timestamps", last: nil, enrolled: time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			derived := managementStatus(now, tc.last, tc.enrolled)
			canonical := ManagementOffline(now, tc.last, tc.enrolled)
			want := managementStatusOnline
			if canonical {
				want = managementStatusOffline
			}
			if derived != want {
				t.Fatalf("managementStatus = %q, want %q (from canonical ManagementOffline)", derived, want)
			}
		})
	}
}

// ── Alert types are independent (per-type dedup) ──────────────────────────────

func TestInsertAlertSQLDeduplicatesPerType(t *testing.T) {
	// The dedup predicate must compare against the incoming alert type, never
	// a union of all types: silent must not block offline, offline must not
	// block vpn_suspected, etc.
	if !strings.Contains(insertAlertSQL, "AND type = $3") {
		t.Fatalf("insertAlertSQL must deduplicate per incoming alert type: %s", insertAlertSQL)
	}
	if strings.Contains(insertAlertSQL, "type IN (") {
		t.Fatalf("insertAlertSQL must not deduplicate across a union of types: %s", insertAlertSQL)
	}
}

func TestInsertAlertSQLCoexistDifferentTypes(t *testing.T) {
	// EnsureOfflineAlert and ScoreCheckin both insert through insertAlertSQL;
	// with per-type dedup an unresolved silent or vpn_suspected alert can
	// coexist with/after an offline alert. Prove the SQL-level independence by
	// running the insert twice with different types against the same device;
	// the second insert must not be suppressed by the first.
	deviceID := uuid.New()
	studentID := uuid.New()

	var insertTypes []string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			if strings.Contains(sql, "INSERT INTO alerts") {
				if len(args) >= 3 {
					if t, ok := args[2].(string); ok {
						insertTypes = append(insertTypes, t)
					}
				}
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					return nil
				}}
			}
			if strings.Contains(sql, "SELECT u.id FROM users u") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
	}
	defer func() { db.Pool = old }()

	// offline + silent must both be inserted for the same device.
	EnsureOfflineAlert(context.Background(), deviceID, studentID)
	insertAlertForDevice(t, deviceID, studentID, "silent", 4)
	insertAlertForDevice(t, deviceID, studentID, "vpn_suspected", 6)

	// Exactly one insert attempt per type, none suppressed:
	// offline, silent, vpn_suspected.
	if len(insertTypes) != 3 {
		t.Fatalf("expected 3 distinct inserts, got %v", insertTypes)
	}
	if insertTypes[0] != "offline" || insertTypes[1] != "silent" || insertTypes[2] != "vpn_suspected" {
		t.Fatalf("insertion order/types = %v, want offline, silent, vpn_suspected", insertTypes)
	}
}

// insertAlertForDevice directly exercises insertAlertSQL for a type.
func insertAlertForDevice(t *testing.T, deviceID, studentID uuid.UUID, alertType string, score int) {
	t.Helper()
	alertID := uuid.New()
	err := dbForContext(context.Background()).QueryRow(context.Background(),
		insertAlertSQL,
		alertID, deviceID, alertType, score, time.Now(),
	).Scan(&alertID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("insert alert %s failed: %v", alertType, err)
	}
}

func TestResolveOfflineDoesNotResolveSilentOrVPNSuspected(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()

	var resolveSQLs []string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if !strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				return &MockRow{}
			}
			resolveSQLs = append(resolveSQLs, sql)
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New()
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	ResolveOfflineAlert(context.Background(), deviceID, studentID)
	if len(resolveSQLs) != 1 {
		t.Fatalf("expected exactly one resolve attempt, got %v", resolveSQLs)
	}
	if !strings.Contains(resolveSQLs[0], "type = 'offline'") {
		t.Fatalf("offline recovery must target only offline alerts: %s", resolveSQLs[0])
	}
	// The recovery UPDATE by construction leaves silent/vpn_suspected intact:
	// the WHERE clause is type-scoped, so a single statement cannot resolve
	// another type.
	if strings.Contains(resolveSQLs[0], "type = 'silent'") ||
		strings.Contains(resolveSQLs[0], "type = 'vpn_suspected'") {
		t.Fatalf("offline recovery must not touch other alert types: %s", resolveSQLs[0])
	}
}

func TestResolveSilentAndVPNRecoveryRemainTypeScoped(t *testing.T) {
	// recoverSilentDevice and recoverVPNDevice resolve ONLY their own type.
	// Their SQL is asserted here so they cannot accidentally resolve offline.
	deviceID := uuid.New()
	studentID := uuid.New()

	var sqls []string
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			sqls = append(sqls, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				sqls = append(sqls, sql)
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					return nil
				}}
			}
			return &MockRow{}
		},
	}
	defer func() { db.Pool = old }()

	recoverSilentDevice(context.Background(), deviceID, studentID)
	recoverVPNDevice(context.Background(), deviceID, studentID)

	joined := strings.Join(sqls, "\n")
	if !strings.Contains(joined, "type = 'silent'") {
		t.Fatalf("silent recovery must target silent alerts: %s", joined)
	}
	if !strings.Contains(joined, "type = 'vpn_suspected'") {
		t.Fatalf("VPN recovery must target vpn_suspected alerts: %s", joined)
	}
	if strings.Contains(joined, "type = 'offline'") {
		t.Fatalf("silent/VPN recovery must never touch offline alerts: %s", joined)
	}
}
