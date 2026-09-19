//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"core/internal/db"
	"core/internal/security"
)

func TestDNSRetryPostgresLifecycle(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "dns_retry_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TABLE users (id uuid PRIMARY KEY, created_by uuid, name text, surname text, is_active bool DEFAULT true, role text DEFAULT 'teacher');
        CREATE TABLE devices (id uuid PRIMARY KEY, student_id uuid, platform text, push_token text, removed_at timestamptz, protection_health jsonb, last_dns_at timestamptz, dns_monitoring_resumed_at timestamptz);
        CREATE TABLE audit_events (id bigserial PRIMARY KEY, actor_id text, actor_role text, action text, target_type text, target_id text, created_at timestamptz);`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := pool.Exec(ctx, db.DNSRetrySchema); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, db.DNSRetryCheckFailedSchema); err != nil {
			t.Fatal(err)
		}
	}
	previousPool, previousPush := db.Pool, sendDNSRetryNudge
	db.Pool = pool
	defer func() { db.Pool, sendDNSRetryNudge = previousPool, previousPush }()
	var pushes atomic.Int32
	sendDNSRetryNudge = func(_ context.Context, _ string) error {
		pushes.Add(1)
		return nil
	}
	teacher, student, device := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, teacher); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, created_by) VALUES ($1,$2)`, student, teacher); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO devices VALUES ($1,$2,'android','push',NULL,'{"dns_protection":"degraded"}',NULL,NULL)`, device, student); err != nil {
		t.Fatal(err)
	}
	create := func(actor uuid.UUID) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/teacher/devices/"+device.String()+"/dns-retry", nil)
		route := chi.NewRouteContext()
		route.URLParams.Add("id", device.String())
		r = r.WithContext(context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, route), ctxTeacherKey{}, teacherCtx{ID: actor, Role: "teacher"}))
		w := httptest.NewRecorder()
		HandleTeacherCreateDNSRetry(w, r)
		return w
	}
	if w := create(uuid.New()); w.Code != 403 {
		t.Fatalf("ownership: %d %s", w.Code, w.Body)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := create(teacher); w.Code != 202 {
				t.Errorf("parallel create: %d %s", w.Code, w.Body)
			}
		}()
	}
	wg.Wait()
	if pushes.Load() != 1 {
		t.Fatalf("duplicate push loop: %d", pushes.Load())
	}
	// A device that is offline keeps the stored request pending; push delivery
	// is never treated as recovery.
	pending, err := pendingDNSRetry(ctx, device, time.Now())
	if err != nil || pending == nil || pending.Status != "requested" || pending.CompletedAt != nil || pending.ReceivedAt != nil {
		t.Fatalf("push marked success: %+v %v", pending, err)
	}
	if got := dnsRetryRequestStatus(*pending, time.Now().Add(11*time.Second)); got != "waiting_for_device" {
		t.Fatalf("offline request must derive waiting_for_device, got %s", got)
	}
	// DNS retry is only offered while the server derives degraded DNS.
	if _, err := pool.Exec(ctx, `UPDATE devices SET protection_health='{"dns_protection":"monitored"}' WHERE id=$1`, device); err != nil {
		t.Fatal(err)
	}
	if w := create(teacher); w.Code != 409 {
		t.Fatalf("monitored device accepted a DNS retry: %d %s", w.Code, w.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE devices SET protection_health='{"dns_protection":"degraded"}' WHERE id=$1`, device); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SECRET_KEY", "dns-integration-secret")
	report := func(deviceID uuid.UUID, status string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(DNSRetryReport{pending.ID, status})
		r := httptest.NewRequest("POST", "/api/mdm/checkin/dns-retry", strings.NewReader(string(body)))
		r.Header.Set("X-Device-ID", security.GenerateDeviceToken(deviceID.String(), "dns-integration-secret"))
		w := httptest.NewRecorder()
		HandleDNSRetryReport(w, r)
		return w
	}
	if w := report(device, "received"); w.Code != 200 {
		t.Fatalf("receipt: %d %s", w.Code, w.Body)
	}
	if w := report(device, "checking"); w.Code != 200 {
		t.Fatalf("checking: %d %s", w.Code, w.Body)
	}
	if w := report(device, "recovered"); w.Code != 200 {
		t.Fatalf("recovered: %d %s", w.Code, w.Body)
	}
	if w := report(device, "still_degraded"); w.Code != 200 {
		t.Fatalf("replay: %d", w.Code)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM dns_retry_requests WHERE id=$1`, pending.ID).Scan(&status); err != nil || status != "recovered" {
		t.Fatal("final result overwritten", err, status)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'teacher.dns_retry.%'`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("receipt/result audit not idempotent: %d %v", count, err)
	}
	if w := create(teacher); w.Code != 429 {
		t.Fatalf("cooldown: %d %s", w.Code, w.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE dns_retry_requests SET requested_at = requested_at - interval '61 seconds'`); err != nil {
		t.Fatal(err)
	}
	if w := create(teacher); w.Code != 202 {
		t.Fatalf("new request: %d %s", w.Code, w.Body)
	}
	pending, err = pendingDNSRetry(ctx, device, time.Now())
	if err != nil || pending == nil {
		t.Fatal(err)
	}
	otherDevice := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO devices (id,student_id,platform,protection_health) VALUES ($1,$2,'android','{"dns_protection":"degraded"}')`, otherDevice, student); err != nil {
		t.Fatal(err)
	}
	if w := report(otherDevice, "recovered"); w.Code != 404 {
		t.Fatalf("cross-device report accepted: %d", w.Code)
	}
	if w := report(device, "check_failed"); w.Code != 200 {
		t.Fatalf("check failed: %d %s", w.Code, w.Body)
	}
	if w := report(device, "recovered"); w.Code != 200 {
		t.Fatalf("check_failed replay: %d %s", w.Code, w.Body)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM dns_retry_requests WHERE id=$1`, pending.ID).Scan(&status); err != nil || status != "check_failed" {
		t.Fatal("check_failed result overwritten", err, status)
	}
	if w := create(teacher); w.Code != 429 {
		t.Fatalf("cooldown after terminal result: %d %s", w.Code, w.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE dns_retry_requests SET requested_at = requested_at - interval '61 seconds'`); err != nil {
		t.Fatal(err)
	}
	if w := create(teacher); w.Code != 202 {
		t.Fatal(w.Code)
	}
	pending, err = pendingDNSRetry(ctx, device, time.Now())
	if err != nil || pending == nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE dns_retry_requests SET requested_at=now()-interval '6 minutes', expires_at=now()-interval '1 minute' WHERE id=$1`, pending.ID); err != nil {
		t.Fatal(err)
	}
	if w := report(device, "recovered"); w.Code != 410 {
		t.Fatalf("expired delivery: %d %s", w.Code, w.Body)
	}
	if next, err := pendingDNSRetry(ctx, device, time.Now()); err != nil || next != nil {
		t.Fatal("stale command delivered", err)
	}
}
