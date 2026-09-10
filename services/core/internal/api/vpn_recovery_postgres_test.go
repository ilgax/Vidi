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

func TestVPNRecoveryPostgresLifecycle(t *testing.T) {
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
	schema := "vpn_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
        CREATE TABLE devices (id uuid PRIMARY KEY, student_id uuid, platform text, push_token text, removed_at timestamptz, protection_health jsonb);
        CREATE TABLE audit_events (id bigserial PRIMARY KEY, actor_id text, actor_role text, action text, target_type text, target_id text, created_at timestamptz);
        CREATE TABLE alerts (id uuid PRIMARY KEY, device_id uuid, type text, score int, triggered_at timestamptz, acknowledged bool, resolved_at timestamptz);`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := pool.Exec(ctx, db.VPNResilienceSchema); err != nil {
			t.Fatal(err)
		}
	}
	previousPool, previousPush, previousHub := db.Pool, sendVPNRecoveryNudge, GlobalHub
	db.Pool, GlobalHub = pool, NewHub()
	defer func() { db.Pool, sendVPNRecoveryNudge, GlobalHub = previousPool, previousPush, previousHub }()
	var pushes atomic.Int32
	sendVPNRecoveryNudge = func(_ context.Context, _ string, visible bool) error {
		if !visible {
			t.Error("visible recovery notification did not enable urgent delivery")
		}
		pushes.Add(1)
		return nil
	}
	teacher, student, device := uuid.New(), uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1);`, teacher)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO users (id, created_by) VALUES ($1,$2)`, student, teacher)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO devices VALUES ($1,$2,'android','push',NULL,'{"vpn_recovery":{"capability_version":2,"recovery_notifications_enabled":true}}')`, device, student)
	if err != nil {
		t.Fatal(err)
	}
	create := func(actor uuid.UUID) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/teacher/devices/"+device.String()+"/vpn-recovery", nil)
		route := chi.NewRouteContext()
		route.URLParams.Add("id", device.String())
		r = r.WithContext(context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, route), ctxTeacherKey{}, teacherCtx{ID: actor, Role: "teacher"}))
		w := httptest.NewRecorder()
		HandleTeacherCreateVPNRecovery(w, r)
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
	pending, err := pendingVPNRecovery(ctx, device, time.Now())
	if err != nil || pending == nil || pending.Status != "requested" {
		t.Fatalf("push marked success: %+v %v", pending, err)
	}
	t.Setenv("SECRET_KEY", "vpn-integration-secret")
	report := func(deviceID uuid.UUID, status string, active bool) *httptest.ResponseRecorder {
		body, _ := json.Marshal(VPNRecoveryReport{pending.ID, status, active})
		r := httptest.NewRequest("POST", "/api/mdm/checkin/vpn-recovery", strings.NewReader(string(body)))
		r.Header.Set("X-Device-ID", security.GenerateDeviceToken(deviceID.String(), "vpn-integration-secret"))
		w := httptest.NewRecorder()
		HandleVPNRecoveryReport(w, r)
		return w
	}
	if w := report(device, "succeeded", false); w.Code != 400 {
		t.Fatalf("no tunnel: %d %s", w.Code, w.Body)
	}
	if w := report(device, "received", false); w.Code != 200 {
		t.Fatalf("receipt: %d %s", w.Code, w.Body)
	}
	if w := report(device, "recovering", false); w.Code != 200 {
		t.Fatalf("recovering: %d %s", w.Code, w.Body)
	}
	if w := report(device, "succeeded", true); w.Code != 200 {
		t.Fatalf("success: %d %s", w.Code, w.Body)
	}
	if w := report(device, "failed", false); w.Code != 200 {
		t.Fatalf("replay: %d", w.Code)
	}
	var status string
	var count int
	if err := pool.QueryRow(ctx, `SELECT status FROM vpn_recovery_requests WHERE id=$1`, pending.ID).Scan(&status); err != nil || status != "succeeded" {
		t.Fatal("final result overwritten", err, status)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'teacher.vpn_restart.%'`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("receipt/result audit not idempotent: %d %v", count, err)
	}
	if w := create(teacher); w.Code != 429 {
		t.Fatalf("cooldown: %d %s", w.Code, w.Body)
	}
	// New request after cooldown; another enrolled device still cannot report it.
	if _, err := pool.Exec(ctx, `UPDATE vpn_recovery_requests SET requested_at = requested_at - interval '61 seconds'`); err != nil {
		t.Fatal(err)
	}
	if w := create(teacher); w.Code != 202 {
		t.Fatalf("new request: %d %s", w.Code, w.Body)
	}
	pending, err = pendingVPNRecovery(ctx, device, time.Now())
	if err != nil || pending == nil {
		t.Fatal(err)
	}
	otherDevice := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO devices (id,student_id,platform) VALUES ($1,$2,'android')`, otherDevice, student); err != nil {
		t.Fatal(err)
	}
	if w := report(otherDevice, "succeeded", true); w.Code != 404 {
		t.Fatalf("cross-device report accepted: %d", w.Code)
	}
	if w := report(device, "consent_required", false); w.Code != 200 {
		t.Fatalf("consent: %d %s", w.Code, w.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE vpn_recovery_requests SET requested_at = requested_at - interval '61 seconds'`); err != nil {
		t.Fatal(err)
	}
	if w := create(teacher); w.Code != 202 {
		t.Fatal(w.Code)
	}
	pending, err = pendingVPNRecovery(ctx, device, time.Now())
	if err != nil || pending == nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE vpn_recovery_requests SET requested_at=now()-interval '6 minutes', expires_at=now()-interval '1 minute' WHERE id=$1`, pending.ID); err != nil {
		t.Fatal(err)
	}
	if w := report(device, "succeeded", true); w.Code != 410 {
		t.Fatalf("expired delivery: %d %s", w.Code, w.Body)
	}
	if next, err := pendingVPNRecovery(ctx, device, time.Now()); err != nil || next != nil {
		t.Fatal("stale command delivered", err)
	}

}

func TestVPNResilienceIncidentsPostgres(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	health := &VPNRecoveryHealth{MonitoringExpected: true, Consent: "unknown", AlwaysOnState: "not_currently_verified"}
	observe := func() {
		t.Helper()
		if err := reconcileVPNIncidents(f.ctx, f.device, f.student, health, now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
	}
	for range 3 {
		observe()
	}
	if f.count(t, "SELECT count(*) FROM incidents") != 0 {
		t.Fatal("isolated loss created a noisy incident")
	}
	health.RepeatedInterruptions = true
	for range 3 {
		observe()
	}
	if f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL") != 1 {
		t.Fatal("duplicate repeated-interruption incident")
	}
	if f.count(t, "SELECT count(*) FROM incidents WHERE type='vpn_repeated_interruptions' AND requires_attention AND NOT confirmed") != 1 {
		t.Fatal("repeated loss must require attention without tamper claim")
	}
	// Brief reconnect retains the device's repeated flag and therefore the same open episode.
	health.TunnelActive = true
	observe()
	if f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL") != 0 {
		t.Fatal("brief reconnect cleared episode")
	}
	now = now.Add(10 * time.Minute)
	health.RepeatedInterruptions = false
	observe()
	if f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL") != 1 {
		t.Fatal("stable episode not resolved")
	}
	health.AlwaysOnState = "disabled"
	observe()
	health.AlwaysOnState = "not_currently_verified"
	observe()
	if f.count(t, "SELECT count(*) FROM incidents WHERE type='vpn_always_on_disabled' AND resolved_at IS NULL") != 1 {
		t.Fatal("unknown cleared confirmed setup problem")
	}
	health.AlwaysOnState = "enabled"
	observe()
	if f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL") != 0 {
		t.Fatal("enabled did not resolve setup incident")
	}
	health.Consent = "required"
	observe()
	if f.count(t, "SELECT count(*) FROM incidents WHERE type='vpn_consent_required' AND requires_attention AND NOT confirmed") != 1 {
		t.Fatal("missing actionable consent incident")
	}
	health.Consent = "granted"
	observe()
	if f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL") != 0 {
		t.Fatal("consent repair not resolved")
	}
	if f.count(t, "SELECT count(*) FROM alerts") != 0 || f.count(t, "SELECT count(*) FROM incident_deliveries") != 0 {
		t.Fatal("VPN health wrote legacy alerts or noisy pushes")
	}
}

func TestVPNResilienceIncidentsPostgresSpecificOutageRoot(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	outage := IncidentObservation{Type: "vpn_offline", DeviceID: &f.device, StudentID: &f.student, At: now.Add(-15 * time.Minute), Impacted: true}
	genericID := f.observe(t, outage)
	for minute := 14; minute >= 0; minute-- {
		outage.At = now.Add(-time.Duration(minute) * time.Minute)
		f.observe(t, outage)
	}
	health := &VPNRecoveryHealth{MonitoringExpected: true, Consent: "granted", AlwaysOnState: "not_currently_verified"}
	visible := func(want string) {
		t.Helper()
		if n := f.count(t, "SELECT count(*) FROM incidents i WHERE "+teacherAttention, f.teacher); n != 1 {
			t.Fatalf("expected one Attention incident, got %d", n)
		}
		if n := f.count(t, "SELECT count(*) FROM incidents i WHERE "+teacherAttention+" AND i.type=$2", f.teacher, want); n != 1 {
			t.Fatalf("expected %s in Attention", want)
		}
	}
	reconcile := func() {
		t.Helper()
		if err := reconcileVPNIncidents(f.ctx, f.device, f.student, health, now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
	}
	reconcile()
	visible("vpn_offline")
	health.RepeatedInterruptions = true
	reconcile()
	visible("vpn_repeated_interruptions")
	health.Consent = "required"
	reconcile()
	visible("vpn_consent_required")
	for range 3 {
		reconcile()
	}
	if n := f.count(t, "SELECT count(*) FROM incidents"); n != 3 {
		t.Fatalf("duplicate episodes: %d", n)
	}
	health.Consent = "granted"
	reconcile()
	visible("vpn_repeated_interruptions")
	health.RepeatedInterruptions = false
	reconcile()
	visible("vpn_offline")
	if n := f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NULL AND root_id IS NULL", genericID); n != 1 {
		t.Fatal("ordinary outage identity/timeline lost")
	}
	// The worker's offline correlation must also retain the specific VPN root.
	health.Consent = "required"
	reconcile()
	f.observe(t, IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true})
	if err := reconcileVPNIncidentRoots(f.ctx, f.device); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "SELECT count(*) FROM incidents child JOIN incidents root ON root.id=child.root_id WHERE child.id=$1 AND root.type='vpn_consent_required'", genericID); n != 1 {
		t.Fatal("offline worker replaced actionable VPN root")
	}
}

func TestVPNResilienceIncidentsPostgresAuthorizedStop(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	health := &VPNRecoveryHealth{MonitoringExpected: true, Consent: "required", AlwaysOnState: "disabled", RepeatedInterruptions: true}
	if err := reconcileVPNIncidents(f.ctx, f.device, f.student, health, now); err != nil {
		t.Fatal(err)
	}
	SetDevMode(f.device, true)
	t.Cleanup(func() { SetDevMode(f.device, false) })
	health.MonitoringExpected = false
	if err := reconcileVPNIncidents(f.ctx, f.device, f.student, health, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"); n != 0 {
		t.Fatalf("authorized stop left %d open VPN incidents", n)
	}
	if n := f.count(t, "SELECT count(*) FROM incident_events WHERE kind='monitoring_ended'"); n != 3 {
		t.Fatalf("missing stop history: %d", n)
	}
}
