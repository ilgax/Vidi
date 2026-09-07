//go:build integration

package api

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestDNSLogPostgresActivityPersistence runs against a disposable, real
// PostgreSQL database supplied by scripts/tests/core-dns-log-postgres.sh. The
// fixture deliberately creates only the tables and columns used by the Core
// DNS-log path, so this test never needs production credentials or a
// production schema.
func TestDNSLogPostgresActivityPersistence(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to test PostgreSQL: %v", err)
	}
	// Register pool cleanup before the schema cleanup below so the disposable
	// schema is dropped while the pool is still usable.
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping test PostgreSQL: %v", err)
	}
	createDNSLogIntegrationSchema(t, ctx, pool)

	oldPool := db.Pool
	oldHub := GlobalHub
	oldRecorder := recordDNSActivityFunc
	db.Pool = pool
	GlobalHub = NewHub()
	recordDNSActivityFunc = recordDNSActivity
	t.Cleanup(func() {
		db.Pool = oldPool
		GlobalHub = oldHub
		recordDNSActivityFunc = oldRecorder
	})

	// Prevent the production receipt-cleanup goroutine from being relevant to
	// this focused persistence test.
	dnsReceiptCleanupMu.Lock()
	oldCleanup := dnsReceiptLastCleanup
	dnsReceiptLastCleanup = time.Now()
	dnsReceiptCleanupMu.Unlock()
	t.Cleanup(func() {
		dnsReceiptCleanupMu.Lock()
		dnsReceiptLastCleanup = oldCleanup
		dnsReceiptCleanupMu.Unlock()
	})

	teacherID := uuid.New()
	studentID := uuid.New()
	deviceID := uuid.New()
	insertIntegrationUser(t, ctx, pool, teacherID, nil)
	insertIntegrationUser(t, ctx, pool, studentID, &teacherID)
	managementAt := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)
	legacyCheckinAt := managementAt.Add(-time.Hour)
	insertIntegrationDevice(t, ctx, pool, deviceID, studentID, "active", managementAt, legacyCheckinAt)

	// Browser-aware activity uses its own semantic row and remains idempotent
	// when the same cluster is observed again with stronger mutable fields.
	browsingDeviceID := uuid.New()
	insertIntegrationAndroidDevice(t, ctx, pool, browsingDeviceID, studentID, "active", managementAt, legacyCheckinAt)
	clusterStartedAt := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Second)
	browsingRequest := func(observedAt time.Time, confidence, queryCount int) DnsLogRequest {
		return DnsLogRequest{
			DeviceID:     browsingDeviceID.String(),
			Domain:       "reddit.com",
			BrowsingOnly: true,
			QueriedAt:    &observedAt,
			Browsing: &BrowsingActivityMetadata{
				Classification:                 "browsing",
				Confidence:                     confidence,
				ForegroundPackage:              "com.android.chrome",
				ForegroundObservedAtUnixMillis: clusterStartedAt.UnixMilli(),
				RootDomain:                     "reddit.com",
				Site:                           "reddit.com",
				ClusterStartedAtUnixMillis:     clusterStartedAt.UnixMilli(),
				DNSQueryCount:                  queryCount,
			},
		}
	}
	if _, err := processDnsLogEntryWithMessageID(ctx, browsingRequest(clusterStartedAt.Add(time.Second), 94, 4), "postgres-browsing-1"); err != nil {
		t.Fatalf("first browsing activity delivery failed: %v", err)
	}
	if _, err := processDnsLogEntryWithMessageID(ctx, browsingRequest(clusterStartedAt.Add(2*time.Second), 98, 7), "postgres-browsing-2"); err != nil {
		t.Fatalf("browsing activity update failed: %v", err)
	}
	var browsingID, confidence, queryCount int
	var browsingLastObserved time.Time
	if err := pool.QueryRow(ctx, `SELECT id, confidence, dns_query_count, last_observed_at
		FROM browsing_activities WHERE device_id = $1`, browsingDeviceID).Scan(&browsingID, &confidence, &queryCount, &browsingLastObserved); err != nil {
		t.Fatalf("read browsing activity: %v", err)
	}
	if browsingID < 1 || confidence != 98 || queryCount != 7 || !browsingLastObserved.Equal(clusterStartedAt.Add(2*time.Second)) {
		t.Fatalf("browsing activity row = id %d, confidence %d, queries %d, observed %s", browsingID, confidence, queryCount, browsingLastObserved)
	}
	var browsingRows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM browsing_activities WHERE device_id = $1", browsingDeviceID).Scan(&browsingRows); err != nil {
		t.Fatalf("count browsing activities: %v", err)
	}
	if browsingRows != 1 {
		t.Fatalf("browsing activity rows = %d, want one idempotent cluster", browsingRows)
	}
	assertIntegrationCounts(t, ctx, pool, browsingDeviceID, 0, 0)

	firstReq := DnsLogRequest{DeviceID: deviceID.String(), Domain: "example.com"}
	firstResp, err := processDnsLogEntryWithMessageID(ctx, firstReq, "postgres-fresh-1")
	if err != nil {
		t.Fatalf("fresh DNS delivery failed: %v", err)
	}
	assertIntegrationCounts(t, ctx, pool, deviceID, 1, 1)

	var firstLastDNS, firstQueriedAt time.Time
	if err := pool.QueryRow(ctx,
		"SELECT devices.last_dns_at, dns_logs.queried_at FROM devices JOIN dns_logs ON dns_logs.device_id = devices.id WHERE devices.id = $1 ORDER BY dns_logs.queried_at DESC LIMIT 1",
		deviceID,
	).Scan(&firstLastDNS, &firstQueriedAt); err != nil {
		t.Fatalf("read fresh DNS timestamps: %v", err)
	}
	if !firstLastDNS.Equal(firstQueriedAt) || !firstLastDNS.Equal(firstResp.QueriedAt) {
		t.Fatalf("fresh activity = %s, log queried_at = %s, response = %s", firstLastDNS, firstQueriedAt, firstResp.QueriedAt)
	}
	assertManagementTimestamps(t, ctx, pool, deviceID, managementAt, legacyCheckinAt)

	// The first delivery below persists its receipt and log, then fails only
	// at the activity step. Retrying the same message_id must repair activity
	// without creating another receipt or dns_log.
	retryDeviceID := uuid.New()
	insertIntegrationDevice(t, ctx, pool, retryDeviceID, studentID, "active", managementAt, legacyCheckinAt)
	retryReq := DnsLogRequest{DeviceID: retryDeviceID.String(), Domain: "retry.example.com"}
	failActivity := true
	recordDNSActivityFunc = func(ctx context.Context, id uuid.UUID, queriedAt time.Time) error {
		if failActivity {
			failActivity = false
			return errors.New("injected activity persistence failure")
		}
		return recordDNSActivity(ctx, id, queriedAt)
	}
	if _, err := processDnsLogEntryWithMessageID(ctx, retryReq, "postgres-retry-1"); err == nil {
		t.Fatal("first delivery must fail after injected activity failure")
	}
	_, err = processDnsLogEntryWithMessageID(ctx, retryReq, "postgres-retry-1")
	if err != nil {
		t.Fatalf("retry delivery failed: %v", err)
	}
	assertIntegrationCounts(t, ctx, pool, retryDeviceID, 1, 1)
	var repairedLastDNS, storedRetryAt time.Time
	if err := pool.QueryRow(ctx,
		"SELECT devices.last_dns_at, dns_logs.queried_at FROM devices JOIN dns_logs ON dns_logs.device_id = devices.id WHERE devices.id = $1 ORDER BY dns_logs.queried_at DESC LIMIT 1",
		retryDeviceID,
	).Scan(&repairedLastDNS, &storedRetryAt); err != nil {
		t.Fatalf("read repaired DNS timestamps: %v", err)
	}
	if !repairedLastDNS.Equal(storedRetryAt) {
		t.Fatalf("repaired activity = %s, stored event = %s", repairedLastDNS, storedRetryAt)
	}

	// An older delayed event cannot move a newer contact timestamp backwards.
	newer := time.Now().UTC().Truncate(time.Microsecond).Add(time.Hour)
	if _, err := pool.Exec(ctx, "UPDATE devices SET last_dns_at = $1 WHERE id = $2", newer, deviceID); err != nil {
		t.Fatalf("seed newer last_dns_at: %v", err)
	}
	if err := recordDNSActivity(ctx, deviceID, firstQueriedAt.Add(-time.Minute)); err != nil {
		t.Fatalf("record delayed DNS activity: %v", err)
	}
	var preserved time.Time
	if err := pool.QueryRow(ctx, "SELECT last_dns_at FROM devices WHERE id = $1", deviceID).Scan(&preserved); err != nil {
		t.Fatalf("read monotonic last_dns_at: %v", err)
	}
	if !preserved.Equal(newer) {
		t.Fatalf("older event moved last_dns_at to %s, want %s", preserved, newer)
	}

	// DNS recovery is independent of IP enrichment. This request deliberately
	// omits IP while the device has a live silent alert.
	silentDeviceID := uuid.New()
	insertIntegrationDevice(t, ctx, pool, silentDeviceID, studentID, "silent", managementAt, legacyCheckinAt)
	alertID := uuid.New()
	if _, err := pool.Exec(ctx,
		"INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged) VALUES ($1, $2, 'silent', 4, $3, false)",
		alertID, silentDeviceID, time.Now().UTC(),
	); err != nil {
		t.Fatalf("insert silent alert: %v", err)
	}
	if _, err := processDnsLogEntryWithMessageID(ctx,
		DnsLogRequest{DeviceID: silentDeviceID.String(), Domain: "silent-recovery.example.com"},
		"postgres-silent-1",
	); err != nil {
		t.Fatalf("IP-independent DNS recovery failed: %v", err)
	}
	var status string
	var resolvedAt *time.Time
	var silentLastDNS time.Time
	if err := pool.QueryRow(ctx,
		"SELECT status, last_dns_at FROM devices WHERE id = $1", silentDeviceID,
	).Scan(&status, &silentLastDNS); err != nil {
		t.Fatalf("read recovered silent device: %v", err)
	}
	if status != "silent" || silentLastDNS.IsZero() {
		t.Fatalf("silent device recovery mutated legacy status = %q, last_dns_at %s", status, silentLastDNS)
	}
	if err := pool.QueryRow(ctx, "SELECT resolved_at FROM alerts WHERE id = $1", alertID).Scan(&resolvedAt); err != nil {
		t.Fatalf("read resolved silent alert: %v", err)
	}
	if resolvedAt == nil {
		t.Fatal("silent alert was not resolved by accepted DNS activity")
	}
	assertManagementTimestamps(t, ctx, pool, silentDeviceID, managementAt, legacyCheckinAt)
}

func createDNSLogIntegrationSchema(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) {
	t.Helper()
	_, err := pool.Exec(ctx, `
CREATE TABLE users (
    id UUID PRIMARY KEY,
    created_by UUID,
    role TEXT NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT true,
    fcm_token TEXT
);
CREATE TABLE devices (
    id UUID PRIMARY KEY,
    student_id UUID NOT NULL REFERENCES users(id),
    udid TEXT NOT NULL,
    platform TEXT NOT NULL,
    status TEXT NOT NULL,
    removed_at TIMESTAMPTZ,
    last_checkin TIMESTAMPTZ,
    last_management_checkin TIMESTAMPTZ,
    last_dns_at TIMESTAMPTZ
);
CREATE TABLE alerts (
    id UUID PRIMARY KEY,
    device_id UUID NOT NULL REFERENCES devices(id),
    type TEXT NOT NULL,
    score INTEGER NOT NULL,
    triggered_at TIMESTAMPTZ NOT NULL,
    resolved_at TIMESTAMPTZ,
    acknowledged BOOLEAN NOT NULL
);
CREATE TABLE dns_logs (
    id BIGSERIAL PRIMARY KEY,
    device_id UUID NOT NULL REFERENCES devices(id),
    domain TEXT NOT NULL,
    queried_at TIMESTAMPTZ NOT NULL,
    blocked BOOLEAN NOT NULL,
    block_reason TEXT,
    block_categories JSONB
);
CREATE TABLE dns_log_receipts (
    message_id TEXT PRIMARY KEY,
    log_id BIGINT NOT NULL,
    device_id UUID NOT NULL,
    domain TEXT NOT NULL,
    blocked BOOLEAN NOT NULL,
    queried_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    block_reason TEXT,
    block_categories JSONB
);
CREATE TABLE browsing_activities (
    id BIGSERIAL PRIMARY KEY,
    device_id UUID NOT NULL REFERENCES devices(id),
    site TEXT NOT NULL,
    classification TEXT NOT NULL,
    confidence INTEGER NOT NULL,
    foreground_package TEXT NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    last_observed_at TIMESTAMPTZ NOT NULL,
    dns_query_count INTEGER NOT NULL,
    UNIQUE (device_id, site, foreground_package, started_at)
);`)
	if err != nil {
		t.Fatalf("create PostgreSQL fixture schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP TABLE IF EXISTS browsing_activities, dns_log_receipts, dns_logs, alerts, devices, users")
	})
}

func insertIntegrationUser(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, id uuid.UUID, createdBy *uuid.UUID) {
	t.Helper()
	role := "teacher"
	if createdBy != nil {
		role = "student"
	}
	if _, err := pool.Exec(ctx, "INSERT INTO users (id, created_by, role) VALUES ($1, $2, $3)", id, createdBy, role); err != nil {
		t.Fatalf("insert integration user: %v", err)
	}
}

func insertIntegrationDevice(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, deviceID, studentID uuid.UUID, status string, managementAt, legacyAt time.Time) {
	t.Helper()
	if _, err := pool.Exec(ctx, `INSERT INTO devices
		(id, student_id, udid, platform, status, removed_at, last_management_checkin, last_checkin)
		VALUES ($1, $2, $3, 'ios', $4, CASE WHEN $4 = 'removed' THEN now() ELSE NULL END, $5, $6)`,
		deviceID, studentID, deviceID.String(), status, managementAt, legacyAt,
	); err != nil {
		t.Fatalf("insert integration device: %v", err)
	}
}

func insertIntegrationAndroidDevice(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, deviceID, studentID uuid.UUID, status string, managementAt, legacyAt time.Time) {
	t.Helper()
	if _, err := pool.Exec(ctx, `INSERT INTO devices
		(id, student_id, udid, platform, status, removed_at, last_management_checkin, last_checkin)
		VALUES ($1, $2, $3, 'android', $4, NULL, $5, $6)`,
		deviceID, studentID, deviceID.String(), status, managementAt, legacyAt,
	); err != nil {
		t.Fatalf("insert Android integration device: %v", err)
	}
}

func assertIntegrationCounts(t *testing.T, ctx context.Context, pool *pgxpool.Pool, deviceID uuid.UUID, wantLogs, wantReceipts int) {
	t.Helper()
	var logs, receipts int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM dns_logs WHERE device_id = $1", deviceID).Scan(&logs); err != nil {
		t.Fatalf("count DNS logs: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM dns_log_receipts WHERE device_id = $1", deviceID).Scan(&receipts); err != nil {
		t.Fatalf("count DNS receipts: %v", err)
	}
	if logs != wantLogs || receipts != wantReceipts {
		t.Fatalf("persisted logs/receipts = %d/%d, want %d/%d", logs, receipts, wantLogs, wantReceipts)
	}
}

func assertManagementTimestamps(t *testing.T, ctx context.Context, pool *pgxpool.Pool, deviceID uuid.UUID, wantManagement, wantLegacy time.Time) {
	t.Helper()
	var management, legacy time.Time
	if err := pool.QueryRow(ctx, "SELECT last_management_checkin, last_checkin FROM devices WHERE id = $1", deviceID).Scan(&management, &legacy); err != nil {
		t.Fatalf("read management timestamps: %v", err)
	}
	if !management.Equal(wantManagement) || !legacy.Equal(wantLegacy) {
		t.Fatalf("management timestamps changed: %s/%s, want %s/%s", management, legacy, wantManagement, wantLegacy)
	}
}
