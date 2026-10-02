//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type incidentFixture struct {
	ctx                                                             context.Context
	pool                                                            *pgxpool.Pool
	teacher, other, dev, student, otherStudent, device, otherDevice uuid.UUID
}

func newIncidentFixture(t *testing.T) incidentFixture {
	t.Helper()
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	schema := "incidents_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		pool.Close()
		_, e := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		if e != nil {
			t.Error(e)
		}
		admin.Close()
	})
	_, err = pool.Exec(ctx, `CREATE TABLE users(id uuid PRIMARY KEY,created_by uuid,role text,is_active boolean DEFAULT true,name text,surname text);
 CREATE TABLE devices(id uuid PRIMARY KEY,student_id uuid REFERENCES users(id),name text,removed_at timestamptz,protection_health jsonb,protection_health_reported_at timestamptz);
 CREATE TABLE alerts(id uuid PRIMARY KEY,device_id uuid,type text,score int,triggered_at timestamptz,acknowledged boolean,resolved_at timestamptz);
 CREATE TABLE repair_jobs(id uuid PRIMARY KEY,device_id uuid,status text DEFAULT 'repairing',created_at timestamptz DEFAULT now(),updated_at timestamptz DEFAULT now());
 CREATE TABLE mdm_commands(id uuid PRIMARY KEY,device_id uuid,purpose text,request_type text,state text,command_uuid uuid,created_at timestamptz);
 CREATE TABLE schedules(student_id uuid,days_of_week int[],start_time time,end_time time,timezone text);
 CREATE TABLE system_settings(key text PRIMARY KEY,value jsonb);
 INSERT INTO system_settings VALUES('maintenance_mode','false');
 CREATE TABLE user_fcm_tokens(user_id uuid,token text UNIQUE);
 CREATE TABLE android_user_switch_events(device_id uuid REFERENCES devices(id),client_event_id uuid,background_at timestamptz,returned_at timestamptz,duration_ms bigint,source text,first_reported_at timestamptz,last_reported_at timestamptz,PRIMARY KEY(device_id,client_event_id));`)
	require.NoError(t, err)
	ddl, err := os.ReadFile("../db/incidents.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(ddl))
	require.NoError(t, err)
	expectationsDDL, err := os.ReadFile("../db/runner_health_expectations.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(expectationsDDL))
	require.NoError(t, err)
	reviewDDL, err := os.ReadFile("../db/incidents_review.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(reviewDDL))
	require.NoError(t, err)
	f := incidentFixture{ctx: withDBPool(ctx, pool), pool: pool, teacher: uuid.New(), other: uuid.New(), dev: uuid.New(), student: uuid.New(), otherStudent: uuid.New(), device: uuid.New(), otherDevice: uuid.New()}
	_, err = pool.Exec(ctx, `ALTER TABLE devices ADD platform text DEFAULT 'android', ADD udid text, ADD os_version text, ADD app_block_policy_revision bigint DEFAULT 0, ADD management_ready_at timestamptz, ADD last_management_checkin timestamptz;
 ALTER TABLE mdm_commands ADD enrollment_id text DEFAULT '', ADD plist text DEFAULT '', ADD profile_identifier text DEFAULT '', ADD desired_revision bigint DEFAULT 0, ADD completed_at timestamptz, ADD error_message text, ADD acknowledged_at timestamptz, ADD read_dispatch_lease_until timestamptz, ADD read_dispatch_after timestamptz DEFAULT now(), ADD read_dispatch_attempts integer DEFAULT 0, ADD read_dispatch_claim uuid;`)
	require.NoError(t, err)
	complianceDDL, err := os.ReadFile("../db/ios_compliance.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(complianceDDL))
	require.NoError(t, err)
	observationDDL, err := os.ReadFile("../db/ios_compliance_observation_time.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(observationDDL))
	require.NoError(t, err)
	remediationDDL, err := os.ReadFile("../db/ios_app_remediation.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(remediationDDL))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `ALTER TABLE devices ADD dev_portal_blocked boolean NOT NULL DEFAULT false`)
	require.NoError(t, err)
	developerDDL, err := os.ReadFile("../../../admin/alembic/versions/62c0e91a4d73_developer_controls.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(developerDDL))
	require.NoError(t, err)
	for id, role := range map[uuid.UUID]string{f.teacher: "teacher", f.other: "teacher", f.dev: "dev", f.student: "student", f.otherStudent: "student"} {
		_, err = pool.Exec(ctx, `INSERT INTO users(id,role,name,surname)VALUES($1,$2,'Test','Student')`, id, role)
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, `UPDATE users SET created_by=$1 WHERE id=$2`, f.teacher, f.student)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET created_by=$1 WHERE id=$2`, f.other, f.otherStudent)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO devices(id,student_id,name) VALUES($1,$2,'Tablet'),($3,$4,'Other Tablet')`, f.device, f.student, f.otherDevice, f.otherStudent)
	require.NoError(t, err)
	return f
}
func (f incidentFixture) enableDevMode(t *testing.T) {
	t.Helper()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO dev_device_state(device_id,desired)
 VALUES($1,'{"dev_mode":true,"bypass_blocking":false,"stealth_mode":false,"hidden_packages":[]}')`, f.device)
	require.NoError(t, err)
}
func (f incidentFixture) observe(t *testing.T, o IncidentObservation) uuid.UUID {
	t.Helper()
	id, err := ObserveIncident(f.ctx, o)
	require.NoError(t, err)
	return id
}
func (f incidentFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(f.ctx, sql, args...).Scan(&n))
	return n
}
func (f incidentFixture) request(method, path, body, role string, user uuid.UUID) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Get("/api/teacher/incidents", HandleIncidentList)
	router.Get("/api/teacher/incidents/counts", HandleIncidentCounts)
	router.Get("/api/teacher/incidents/{id}", HandleIncidentDetail)
	router.Post("/api/teacher/incidents/{id}/acknowledge", HandleIncidentAcknowledge)
	router.Delete("/api/teacher/incidents/{id}", HandleIncidentDelete)
	router.Get("/api/teacher/system-incidents", HandleIncidentList)
	router.Get("/api/teacher/system-incidents/{id}", HandleIncidentDetail)
	router.Post("/api/teacher/system-incidents/{id}/acknowledge", HandleIncidentAcknowledge)
	router.Put("/api/teacher/incidents/preferences/{type}", HandleIncidentPreference)
	router.Get("/api/teacher/incidents/preferences/{type}", HandleIncidentPreference)
	router.Get("/api/teacher/devices/{id}/user-switches", HandleTeacherGetUserSwitches)
	router.Put("/api/teacher/incidents/mutes/{id}", HandleIncidentMute)
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: user, Role: role}))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestIncidentDeleteHidesAcknowledgedIncidentUntilItHappensAgain(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	o := IncidentObservation{Type: "vpn_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
	id := f.observe(t, o)
	for minute := 1; minute <= 15; minute++ {
		o.At = now.Add(time.Duration(minute) * time.Minute)
		f.observe(t, o)
	}
	path := "/api/teacher/incidents/" + id.String()
	listed := func() bool {
		rec := f.request("GET", "/api/teacher/incidents", "", "teacher", f.teacher)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		return strings.Contains(rec.Body.String(), id.String())
	}
	require.True(t, listed())

	rec := f.request("DELETE", path, "", "teacher", f.teacher)
	require.Equal(t, http.StatusConflict, rec.Code, "only acknowledged incidents can be deleted")
	rec = f.request("DELETE", path, "", "teacher", f.other)
	require.Equal(t, http.StatusNotFound, rec.Code, "other teachers cannot reach the incident")

	rec = f.request("POST", path+"/acknowledge", "", "teacher", f.teacher)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	rec = f.request("DELETE", path, "", "teacher", f.teacher)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.False(t, listed())
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1", id), "the incident itself is kept")

	o.Healthy = true
	o.At = now.Add(16 * time.Minute)
	f.observe(t, o)
	require.False(t, listed(), "recovering does not bring it back")
	o.Healthy = false
	for minute := 17; minute <= 32; minute++ {
		o.At = now.Add(time.Duration(minute) * time.Minute)
		require.Equal(t, id, f.observe(t, o))
	}
	require.True(t, listed(), "a new occurrence brings it back")
}

func TestIncidentsPostgresLifecycle(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	o := IncidentObservation{Type: "vpn_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
	id := f.observe(t, o)
	require.NotEqual(t, uuid.Nil, id)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	// Identical reports neither count as another failure nor write a new version.
	for n := 0; n < 5; n++ {
		require.Equal(t, id, f.observe(t, o))
	}
	require.Equal(t, 1, f.count(t, "SELECT version FROM incidents WHERE id=$1", id))
	o.At = now.Add(61 * time.Second)
	o.RecoveryEvent = "recovery_started"
	f.observe(t, o)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE state='recovering'"))
	o.RecoveryEvent = ""
	for minute := 2; minute <= 15; minute++ {
		o.At = now.Add(time.Duration(minute) * time.Minute)
		f.observe(t, o)
	}
	rec := f.request("POST", "/api/teacher/incidents/"+id.String()+"/acknowledge", "", "teacher", f.teacher)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
	rec = f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), id.String())
	o.Healthy = true
	o.At = now.Add(16 * time.Minute)
	f.observe(t, o)
	o.Healthy = false
	o.At = now.Add(17 * time.Minute)
	require.Equal(t, id, f.observe(t, o))
	require.Equal(t, 2, f.count(t, "SELECT occurrence_count FROM incidents WHERE id=$1", id))
	o.Healthy = true
	o.At = now.Add(18 * time.Minute)
	f.observe(t, o)
	for minute := 19; minute <= 24; minute++ {
		o.At = now.Add(time.Duration(minute) * time.Minute)
		f.observe(t, o)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE state='resolved'"))
	o.Healthy = false
	o.At = now.Add(30 * time.Minute)
	require.NotEqual(t, id, f.observe(t, o))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries"), "critical VPN process loss must not push")
}

func TestIncidentsPostgresConcurrency(t *testing.T) {
	f := newIncidentFixture(t)
	o := IncidentObservation{Type: "device_admin_revoked", DeviceID: &f.device, StudentID: &f.student, At: time.Now(), Impacted: true, Confirmed: true}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for n := 0; n < 12; n++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := ObserveIncident(f.ctx, o); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='teacher'"))
}

func TestIncidentsPostgresAudienceOwnershipAndSuppression(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO schedules VALUES($1,'{}','09:00','17:00','Europe/Istanbul')`, f.student)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO incident_mutes(student_id,user_id,until_at) VALUES($1,$2,now()+interval '1 hour')`, f.student, f.teacher)
	require.NoError(t, err)
	since := now.Add(-2 * time.Hour)
	o := IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: now, Since: &since, Impacted: true}
	offline := f.observe(t, o)
	rec := f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), offline.String())
	o.Type = "mdm_removed"
	o.Confirmed = true
	o.Details = map[string]any{"secret_diagnostic": "hidden"}
	tamper := f.observe(t, o)
	rec = f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), tamper.String())
	require.NotContains(t, rec.Body.String(), "secret_diagnostic")
	for _, user := range []uuid.UUID{f.other, f.dev} {
		rec = f.request("GET", "/api/teacher/incidents/"+tamper.String(), "", "teacher", user)
		require.Equal(t, 404, rec.Code)
	}
	rec = f.request("POST", "/api/teacher/incidents/"+tamper.String()+"/acknowledge", "", "teacher", f.other)
	require.Equal(t, 404, rec.Code)
	rec = f.request("GET", "/api/teacher/system-incidents", "", "teacher", f.teacher)
	require.Equal(t, 403, rec.Code)
	rec = f.request("PUT", "/api/teacher/incidents/preferences/mdm_removed", `{"visible":false}`, "teacher", f.teacher)
	require.Equal(t, 400, rec.Code)
	rec = f.request("PUT", "/api/teacher/incidents/preferences/vpn_offline", `{"visible":false,"grace_seconds":99999}`, "teacher", f.teacher)
	require.Equal(t, 400, rec.Code)
	rec = f.request("PUT", "/api/teacher/incidents/preferences/vpn_offline", `{"visible":false,"warning_attention":false}`, "teacher", f.teacher)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	rec = f.request("PUT", "/api/teacher/incidents/mutes/"+f.otherStudent.String(), `{"until":"2099-01-01T00:00:00Z"}`, "teacher", f.teacher)
	require.Equal(t, 404, rec.Code)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
}

func TestIncidentsPostgresDevEscalationAndCorrelation(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	o := IncidentObservation{Type: "dns_backend_outage", Component: "dns", Key: "shared-upstream", At: now}
	root := f.observe(t, o)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='dev'"))
	o.Impacted = true
	o.At = now.Add(time.Second)
	f.observe(t, o)
	f.observe(t, o)
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='dev'"))
	require.NoError(t, RecordCorrelatedImpact(f.ctx, root, f.device, f.student, false, true))
	require.NoError(t, RecordCorrelatedImpact(f.ctx, root, f.otherDevice, f.otherStudent, false, true))
	rec := f.request("GET", "/api/teacher/incidents/"+root.String(), "", "teacher", f.teacher)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), f.device.String())
	require.NotContains(t, rec.Body.String(), f.otherDevice.String())
	require.Contains(t, rec.Body.String(), `"affected_count":1`)
	rec = f.request("GET", "/api/teacher/system-incidents/"+root.String(), "", "dev", f.dev)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"affected_count":2`)
	require.NoError(t, RecordCorrelatedImpact(f.ctx, root, f.device, f.student, true, false))
	require.NoError(t, RecordCorrelatedImpact(f.ctx, root, f.otherDevice, f.otherStudent, true, false))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE dev_severity='warning' AND resolved_at IS NULL"))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	o.Impacted = false
	o.Healthy = true
	o.At = now.Add(time.Minute)
	f.observe(t, o)
	o.At = now.Add(7 * time.Minute)
	f.observe(t, o)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE state='resolved'"))
}

func TestIncidentsPostgresFiltersCutoverRetention(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	o := IncidentObservation{Type: "usage_access_revoked", DeviceID: &f.device, StudentID: &f.student, At: now, Confirmed: true, Impacted: true}
	id := f.observe(t, o)
	for _, query := range []string{"limit=1", "student_id=" + f.student.String(), "device_id=" + f.device.String(), "search=Tablet", "severity=critical", "type=usage_access_revoked", "state=active", "acknowledged=false", "from=" + now.Add(-time.Hour).Format(time.RFC3339)} {
		rec := f.request("GET", "/api/teacher/incidents?"+query, "", "teacher", f.teacher)
		require.Equal(t, 200, rec.Code, query+": "+rec.Body.String())
		require.Contains(t, rec.Body.String(), id.String())
	}
	for _, query := range []string{"limit=-1", "limit=101", "offset=bad", "student_id=bad", "severity=urgent", "type=unknown", "from=bad", "acknowledged=maybe"} {
		rec := f.request("GET", "/api/teacher/incidents?"+query, "", "teacher", f.teacher)
		require.Equal(t, 400, rec.Code, query)
	}
	legacy := uuid.New()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO alerts(id,device_id,type,triggered_at) VALUES($1,$2,'removed',now())`, legacy, f.device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE incident_control SET enabled=true`)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO alerts(id,device_id,type,triggered_at) VALUES($1,$2,'silent',now())`, uuid.New(), f.device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE alerts SET resolved_at=now()`)
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	_, err = f.pool.Exec(f.ctx, `UPDATE incidents SET first_seen_at=now()-interval '90 days'`)
	require.NoError(t, err)
	require.NoError(t, CleanupIncidents(f.ctx, now))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	_, err = f.pool.Exec(f.ctx, `UPDATE incidents SET state='resolved',resolved_at=now()-interval '31 days'`)
	require.NoError(t, err)
	require.NoError(t, CleanupIncidents(f.ctx, now))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents"))
}

func TestIncidentsPostgresNoFabricatedTampering(t *testing.T) {
	f := newIncidentFixture(t)
	id := f.observe(t, IncidentObservation{Type: "vpn_permission_revoked", DeviceID: &f.device, StudentID: &f.student, At: time.Now(), Impacted: true})
	require.Equal(t, uuid.Nil, id)
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents"))
	for _, kind := range []string{"device_admin_revoked", "mdm_removed", "vpn_permission_revoked", "vidi_disabled", "vidi_uninstalled"} {
		t.Run(kind, func(t *testing.T) {
			f := newIncidentFixture(t)
			f.observe(t, IncidentObservation{Type: kind, DeviceID: &f.device, StudentID: &f.student, At: time.Now(), Confirmed: true, Impacted: true})
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='teacher'"))
		})
	}
}

// Keep imports of the standard HTTP/JSON contracts exercised rather than testing
// only SQL counts: all API responses use the application's data envelope.
func TestIncidentsPostgresBadgeEnvelope(t *testing.T) {
	f := newIncidentFixture(t)
	rec := f.request(http.MethodGet, "/api/teacher/incidents/counts", "", "teacher", f.teacher)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var body struct {
		Data map[string]int `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, 0, body.Data["teacher"], fmt.Sprint(body))
}

func TestIncidentsPostgresSystemBadgeExcludesAcknowledged(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now().UTC()
	first := f.observe(t, IncidentObservation{Type: "dns_backend_outage", Component: "dns", Key: "first", At: now, Impacted: true})
	f.observe(t, IncidentObservation{Type: "dns_backend_outage", Component: "dns", Key: "second", At: now, Impacted: true})
	devCount := func(user uuid.UUID) int {
		rec := f.request(http.MethodGet, "/api/teacher/incidents/counts", "", "dev", user)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var body struct {
			Data map[string]int `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		return body.Data["dev"]
	}
	require.Equal(t, 2, devCount(f.dev))
	rec := f.request(http.MethodPost, "/api/teacher/system-incidents/"+first.String()+"/acknowledge", "", "dev", f.dev)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 1, devCount(f.dev))
	// Acknowledgement is per user; another dev still sees both.
	require.Equal(t, 2, devCount(uuid.New()))
}

func TestIncidentsPostgresDeliveryRestartAndOwnership(t *testing.T) {
	f := newIncidentFixture(t)
	f.observe(t, IncidentObservation{Type: "mdm_removed", DeviceID: &f.device, StudentID: &f.student, Confirmed: true, Impacted: true})
	_, err := f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens(user_id,token) VALUES($1,'success'),($1,'retry')`, f.teacher)
	require.NoError(t, err)
	calls := map[string]int{}
	sender := func(_ context.Context, token, title, body string, data map[string]string, tag string) error {
		calls[token]++
		require.Equal(t, f.teacher.String(), data["recipient_user_id"])
		require.Contains(t, data["url"], "/alerts?incident=")
		require.NotEmpty(t, title)
		require.NotEmpty(t, body)
		if token == "retry" {
			return fmt.Errorf("provider rejected")
		}
		return nil
	}
	require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
	require.Equal(t, 1, calls["success"])
	require.Equal(t, 1, calls["retry"])
	_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET next_attempt_at=now()`)
	require.NoError(t, err)
	// Simulate a process restart and a token reassigned to another account.
	_, err = f.pool.Exec(f.ctx, `UPDATE user_fcm_tokens SET user_id=$1 WHERE token='retry'`, f.other)
	require.NoError(t, err)
	require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
	require.Equal(t, 1, calls["success"])
	require.Equal(t, 1, calls["retry"])
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE delivered_at IS NOT NULL"))
}

func TestIncidentsPostgresScheduleCodecAndDiscreteHistory(t *testing.T) {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `INSERT INTO schedules VALUES($1,'{0,1,2,3,4,5,6}','00:00','23:59:59','Europe/Istanbul')`, f.student)
	require.NoError(t, err)
	active, err := isStudentInActiveHours(f.ctx, f.student)
	require.NoError(t, err)
	require.True(t, active, "a real PostgreSQL TIME must not silently fail scanning")
	o := IncidentObservation{Type: "device_removed", DeviceID: &f.device, StudentID: &f.student, OccurrenceKey: "removal-one"}
	id := f.observe(t, o)
	require.Equal(t, id, f.observe(t, o))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE state='resolved'"))
}

func TestIncidentsPostgresDNSBackendEvidence(t *testing.T) {
	f := newIncidentFixture(t)
	report := func(device uuid.UUID, health string) {
		_, err := f.pool.Exec(f.ctx, `UPDATE devices SET protection_health=$2,protection_health_reported_at=now() WHERE id=$1`, device, health)
		require.NoError(t, err)
	}
	degraded := `{"dns_protection":"degraded","dns_protection_degraded_reason":"http_5xx","dns_protection_degraded_duration_ms":120000}`
	report(f.device, degraded)
	require.NoError(t, ReconcileDNSBackendIncidents(f.ctx))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents"))
	report(f.otherDevice, degraded)
	require.NoError(t, ReconcileDNSBackendIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='dns_backend_outage' AND dev_severity='critical'"))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_affected WHERE impacted"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	var root uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT id FROM incidents WHERE type='dns_backend_outage'").Scan(&root))
	// A mute affects only the owner's view of shared impact.
	resp := f.request("PUT", "/api/teacher/incidents/mutes/"+f.student.String(), `{"until":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`, "teacher", f.teacher)
	require.Equal(t, 200, resp.Code, resp.Body.String())
	resp = f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.NotContains(t, resp.Body.String(), root.String())
	resp = f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.other)
	require.Contains(t, resp.Body.String(), root.String())
	report(f.device, `{"dns_protection":"monitored"}`)
	require.NoError(t, ReconcileDNSBackendIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_affected WHERE impacted"))
	// Stale evidence is unknown, never a fabricated successful recovery.
	_, err := f.pool.Exec(f.ctx, `UPDATE devices SET protection_health_reported_at=now()-interval '10 minutes' WHERE id=$1`, f.otherDevice)
	require.NoError(t, err)
	require.NoError(t, ReconcileDNSBackendIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL AND dev_severity='warning'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_affected WHERE recovered_at IS NULL"))
	report(f.otherDevice, `{"dns_protection":"monitored"}`)
	require.NoError(t, ReconcileDNSBackendIncidents(f.ctx))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_affected WHERE recovered_at IS NULL"))
	_, err = f.pool.Exec(f.ctx, `UPDATE incidents SET healthy_since=now()-interval '6 minutes' WHERE id=$1`, root)
	require.NoError(t, err)
	require.NoError(t, ReconcileDNSBackendIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
}

func TestIncidentsPostgresMDMRetryRequiresAcknowledgement(t *testing.T) {
	f := newIncidentFixture(t)
	command := func(state string, at time.Time) {
		_, err := f.pool.Exec(f.ctx, `INSERT INTO mdm_commands VALUES($1,$2,'protection','InstallProfile',$3,$4,$5)`, uuid.New(), f.device, state, uuid.New(), at)
		require.NoError(t, err)
	}
	now := time.Now()
	command("failed", now.Add(-time.Hour))
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	command("queued", now)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE healthy_since IS NULL AND dev_severity='critical'"))
	command("acknowledged", now.Add(time.Second))
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_affected WHERE recovered_at IS NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries"))
}
