//go:build integration

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func acceptTestComplianceReport(ctx context.Context, cmd mdmCommandRow, report commandReport) error {
	now, contract := time.Now().UTC(), time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	return acceptComplianceReportWithReceipt(ctx, cmd, report, complianceResultReceipt{&now, &contract})
}

func newComplianceFixture(t *testing.T) (incidentFixture, complianceKeys) {
	t.Helper()
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `CREATE TABLE app_block_rules(id uuid,package_name text,rule_type text,mode text,config jsonb,app_label text,student_id uuid,device_id uuid,created_by uuid,platform text);
 CREATE TABLE mdm_installed_apps(device_id uuid,bundle_id text,name text,version text,captured_at timestamptz,PRIMARY KEY(device_id,bundle_id));
 CREATE TABLE mdm_installed_app_inventory(device_id uuid PRIMARY KEY,captured_at timestamptz);
 CREATE TABLE audit_events(actor_id text,actor_role text,action text,target_type text,target_id text,details text,created_at timestamptz);
 UPDATE devices SET platform='ios',udid=id::text,management_ready_at=now();`)
	require.NoError(t, err)
	keys := testComplianceKeys(t)
	require.NoError(t, initializeComplianceEnrollments(f.ctx, keys))
	return f, keys
}

func (f incidentFixture) complianceRule(t *testing.T, device uuid.UUID, id, label string) {
	t.Helper()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO app_block_rules(id,package_name,rule_type,mode,app_label,created_by,platform,device_id)
 SELECT $1,$2,'always_block','configured',$3,u.created_by,'ios',d.id FROM devices d JOIN users u ON u.id=d.student_id WHERE d.id=$4;
 `, uuid.New(), id, label, device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET app_block_policy_revision=app_block_policy_revision+1 WHERE id=$1`, device)
	require.NoError(t, err)
}

func (f incidentFixture) prepareCompliance(t *testing.T, device uuid.UUID) mdmCommandRow {
	t.Helper()
	var generation, student uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT ios_enrollment_generation,student_id FROM devices WHERE id=$1`, device).Scan(&generation, &student))
	policy, fingerprint, err := compliancePolicy(f.ctx, device, time.Now())
	require.NoError(t, err)
	require.NoError(t, complianceTransaction(f.ctx, func(ctx context.Context, tx sqlExecutor) error {
		if err := reconcileComplianceApps(ctx, device, student, generation, policy, time.Now().UTC(), false); err != nil {
			return err
		}
		// Match the scheduler's durable current-policy state. Individual tests
		// can then introduce explicit historical or newly due obligations.
		raw, err := json.Marshal(policy)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET policy_fingerprint=$3,requested_apps=$4,was_monitored=true,follow_up=false,last_hour=$5,slot_at=now(),slot_handled=true WHERE device_id=$1 AND generation=$2`, device, generation, fingerprint, raw, time.Now().Unix()/3600); err != nil {
			return err
		}
		return prepareComplianceCommand(ctx, tx, device, generation, device.String(), policy, fingerprint, "test", nil, time.Now().UTC())
	}))
	var command uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT command_uuid FROM ios_compliance_scans WHERE device_id=$1 ORDER BY sequence DESC LIMIT 1`, device).Scan(&command))
	row, err := lookupCommandByUUID(f.ctx, command.String())
	require.NoError(t, err)
	return row
}

func (f incidentFixture) reportCompliance(t *testing.T, cmd mdmCommandRow, apps ...reportedApp) {
	t.Helper()
	require.NoError(t, acceptTestComplianceReport(f.ctx, cmd, commandReport{CommandUUID: cmd.CommandUUID.String(), Status: "Acknowledged", InstalledAppsPresent: true, InstalledApps: apps}))
	require.NoError(t, projectComplianceResults(f.ctx))
}

func TestIncidentsPostgresIOSComplianceLifecycleAndIsolation(t *testing.T) {
	f, _ := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.roblox.RobloxMobile", "Roblox")
	f.complianceRule(t, f.device, "com.example.other", "Other")
	f.complianceRule(t, f.otherDevice, "com.roblox.RobloxMobile", "Roblox")
	_, err := f.pool.Exec(f.ctx, `WITH app AS (INSERT INTO mdm_installed_apps VALUES($1,'com.unrelated.app','Unrelated','1',now()-interval '1 day')) INSERT INTO mdm_installed_app_inventory VALUES($1,now()-interval '1 day')`, f.device)
	require.NoError(t, err)
	first := f.prepareCompliance(t, f.device)
	positive := []reportedApp{{Identifier: "com.roblox.RobloxMobile"}, {Identifier: "com.example.other", Name: "Other"}}
	// Receipt is durable before projection, including a simulated process stop.
	require.NoError(t, acceptTestComplianceReport(f.ctx, first, commandReport{CommandUUID: first.CommandUUID.String(), Status: "Acknowledged", InstalledAppsPresent: true, InstalledApps: positive}))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE result IS NOT NULL AND processed_at IS NULL"))
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_installed_apps WHERE bundle_id='com.unrelated.app'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_installed_app_inventory WHERE captured_at<now()-interval '23 hours'"))
	f.reportCompliance(t, first, positive...)
	second := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, second, positive...)
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents"))
	other := f.prepareCompliance(t, f.otherDevice)
	f.reportCompliance(t, other, positive[0])
	require.Equal(t, 3, f.count(t, "SELECT count(*) FROM incidents"))
	list := f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.Equal(t, 200, list.Code)
	require.Contains(t, list.Body.String(), "Roblox")
	require.NotContains(t, list.Body.String(), f.otherDevice.String())
	require.NotContains(t, list.Body.String(), "seed")
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents WHERE confirmed"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM alerts"))
	var incident uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT id FROM incidents WHERE device_id=$1 ORDER BY id LIMIT 1", f.device).Scan(&incident))
	ack := f.request("POST", "/api/teacher/incidents/"+incident.String()+"/acknowledge", "", "teacher", f.teacher)
	require.Equal(t, 200, ack.Code)
	require.Equal(t, 3, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
	clean := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, clean)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_events WHERE kind='app_absent'"))
	// Delayed duplicate and pruned-source replay cannot recreate either episode.
	f.reportCompliance(t, first, positive...)
	_, err = f.pool.Exec(f.ctx, "DELETE FROM ios_compliance_scans WHERE command_uuid=$1", first.CommandUUID)
	require.NoError(t, err)
	f.reportCompliance(t, first, positive...)
	require.Equal(t, 3, f.count(t, "SELECT count(*) FROM incidents"))
	reappearance := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, reappearance, positive...)
	require.Equal(t, 5, f.count(t, "SELECT count(*) FROM incidents"))
	_, err = f.pool.Exec(f.ctx, "DELETE FROM app_block_rules WHERE device_id=$1", f.device)
	require.NoError(t, err)
	var generation uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT ios_enrollment_generation FROM devices WHERE id=$1", f.device).Scan(&generation))
	require.NoError(t, complianceTransaction(f.ctx, func(ctx context.Context, _ sqlExecutor) error {
		return reconcileComplianceApps(ctx, f.device, f.student, generation, map[string]string{}, time.Now(), false)
	}))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_events WHERE kind='restriction_no_longer_applies'"))
}

func TestIncidentsPostgresIOSCompliancePolicyScopeAndSchedules(t *testing.T) {
	f, _ := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.one.app", "One")
	first := f.prepareCompliance(t, f.device)
	f.complianceRule(t, f.device, "com.two.app", "Two")
	f.reportCompliance(t, first, reportedApp{Identifier: "com.one.app"})
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_apps WHERE bundle_id='com.two.app' AND observation='unknown'"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE last_success_at IS NOT NULL"))
	_, err := f.pool.Exec(f.ctx, `INSERT INTO schedules VALUES($1,ARRAY[]::integer[],'00:00','00:01','UTC')`, f.student)
	require.NoError(t, err)
	second := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, second, reportedApp{Identifier: "com.one.app"}, reportedApp{Identifier: "com.two.app", Installing: true})
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE suppressed AND suppression_reason='schedule'"))
	list := f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.NotContains(t, list.Body.String(), "com.one.app")
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_apps WHERE observation='installing'"))
	_, err = f.pool.Exec(f.ctx, "DELETE FROM schedules")
	require.NoError(t, err)
	mute := f.request("PUT", "/api/teacher/incidents/mutes/"+f.student.String(), fmt.Sprintf("{\"until\":\"%s\"}", time.Now().Add(30*time.Minute).UTC().Format(time.RFC3339)), "teacher", f.teacher)
	require.Equal(t, 200, mute.Code, mute.Body.String())
	third := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, third, reportedApp{Identifier: "com.one.app"}, reportedApp{Identifier: "com.two.app"})
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	list = f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.NotContains(t, list.Body.String(), "com.one.app")
	// Reenrollment reuses UDID but changes the local generation only once.
	var oldGeneration, newGeneration uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT ios_enrollment_generation FROM devices WHERE id=$1", f.device).Scan(&oldGeneration))
	_, err = f.pool.Exec(f.ctx, "UPDATE devices SET removed_at=now() WHERE id=$1", f.device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, "UPDATE devices SET removed_at=NULL WHERE id=$1", f.device)
	require.NoError(t, err)
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT ios_enrollment_generation FROM devices WHERE id=$1", f.device).Scan(&newGeneration))
	require.NotEqual(t, oldGeneration, newGeneration)
	_, err = f.pool.Exec(f.ctx, "UPDATE devices SET last_management_checkin=now() WHERE id=$1", f.device)
	require.NoError(t, err)
	var unchanged uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT ios_enrollment_generation FROM devices WHERE id=$1", f.device).Scan(&unchanged))
	require.Equal(t, newGeneration, unchanged)
}

func TestIncidentsPostgresIOSComplianceReplicaClaimsAndCorrelation(t *testing.T) {
	f, keys := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.one.app", "One")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_commands WHERE purpose='ios:AppCompliance'"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='ios_native_clients'")) // Profile-only fixture has no native rows.
	var command uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT command_uuid FROM ios_compliance_scans").Scan(&command))
	var body string
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT plist FROM mdm_commands WHERE command_uuid=$1", command).Scan(&body))
	require.Contains(t, body, command.String())
	raw := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict><key>CommandUUID</key><string>%s</string><key>Status</key><string>Acknowledged</string><key>InstalledApplicationList</key><array/></dict></plist>`, command)))
	payload, _ := json.Marshal(map[string]any{"topic": "mdm.Connect", "acknowledge_event": map[string]any{"command_uuid": command.String(), "status": "Acknowledged", "raw_payload": raw, "ids": map[string]string{"id": f.otherDevice.String()}}})
	require.Error(t, handleAcknowledge(f.ctx, payload, f.otherDevice.String()))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE response_at IS NOT NULL"))
	payload, _ = json.Marshal(map[string]any{"topic": "mdm.Connect", "acknowledge_event": map[string]any{"command_uuid": command.String(), "status": "Acknowledged", "raw_payload": raw, "ids": map[string]string{"id": f.device.String()}}})
	nano := newNanoComplianceFixture(t, true)
	cmd, err := lookupCommandByUUID(f.ctx, command.String())
	require.NoError(t, err)
	observed := time.Now().UTC()
	nano.result(t, cmd, &observed)
	require.NoError(t, handleAcknowledge(f.ctx, payload, f.device.String()))
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE last_success_at IS NOT NULL"))
}

func TestIncidentsPostgresIOSComplianceSeedAction(t *testing.T) {
	f, _ := newComplianceFixture(t)
	router := chi.NewRouter()
	router.Post("/api/teacher/devices/{id}/ios/compliance/secret", HandleIOSComplianceSecret)
	// Real authorization middleware is separately tested; here exercise the
	// effective/actor binding and transactional sensitive-action audit.
	req := httptest.NewRequest("POST", "/api/teacher/devices/"+f.device.String()+"/ios/compliance/secret", strings.NewReader(`{"action":"reveal","confirmed":false}`))
	req = req.WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: f.dev, Role: "dev", ActorID: f.dev, ActorRole: "dev"}))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	require.Equal(t, 400, response.Code)
}

func TestIncidentsPostgresIOSComplianceMonitoringCatchup(t *testing.T) {
	f, keys := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.one.app", "One")
	_, err := f.pool.Exec(f.ctx, `INSERT INTO schedules VALUES($1,ARRAY[]::integer[],'00:00','00:01','UTC')`, f.student)
	require.NoError(t, err)
	for n := 0; n < 2; n++ {
		_, err = reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
		require.NoError(t, err)
	}
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE freshness='no_restrictions'"))
	var fingerprint string
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT seed_fingerprint FROM ios_compliance_enrollments WHERE device_id=$1", f.device).Scan(&fingerprint))
	require.NoError(t, initializeComplianceEnrollments(f.ctx, keys))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE seed_fingerprint=$1", fingerprint))
	now := time.Now().UTC()
	_, err = f.pool.Exec(f.ctx, `UPDATE schedules SET days_of_week=ARRAY[0,1,2,3,4,5,6],start_time='00:00',end_time='23:59:59'`)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_compliance_enrollments SET last_hour=$2,slot_at=$3,slot_handled=false,was_monitored=false,reconcile_at=now()-interval '1 second' WHERE device_id=$1`, f.device, now.Unix()/3600-8, now.Add(-8*time.Hour))
	require.NoError(t, err)
	_, err = reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
	// A due independent hourly slot during a pending catch-up coalesces; no
	// offline backlog is sent, and the newer obligation remains durable.
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_compliance_enrollments SET slot_at=now()-interval '1 second',slot_handled=false,reconcile_at=now()-interval '1 second' WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	_, err = reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE device_id=$1 AND follow_up", f.device))
	var command uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT command_uuid FROM ios_compliance_scans").Scan(&command))
	cmd, err := lookupCommandByUUID(f.ctx, command.String())
	require.NoError(t, err)
	f.reportCompliance(t, cmd)
	_, err = f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET reconcile_at=now()-interval '1 second' WHERE device_id=$1", f.device)
	require.NoError(t, err)
	_, err = reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
	require.NoError(t, err)
	// The device actually responded after that obligation became due, with
	// current scope. It completes both obligations without a redundant scan.
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE device_id=$1 AND due_since IS NULL AND NOT follow_up", f.device))
	// Its next independent hourly slot is still scheduled normally.
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_compliance_enrollments SET last_hour=$2,slot_at=now()-interval '1 second',slot_handled=false,reconcile_at=now()-interval '1 second' WHERE device_id=$1`, f.device, now.Unix()/3600+1)
	require.NoError(t, err)
	_, err = reconcileNextComplianceEnrollment(f.ctx, keys, now.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE state IN ('prepared','pending','not_now')"))
}

func TestIncidentsPostgresIOSComplianceProjectionRetryAndRetirement(t *testing.T) {
	f, keys := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.one.app", "One")
	cmd := f.prepareCompliance(t, f.device)
	require.NoError(t, acceptTestComplianceReport(f.ctx, cmd, commandReport{CommandUUID: cmd.CommandUUID.String(), Status: "Acknowledged", InstalledAppsPresent: true, InstalledApps: []reportedApp{{Identifier: "com.one.app"}}}))
	_, err := f.pool.Exec(f.ctx, `CREATE FUNCTION reject_compliance_incident() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected source projection failure'; END $$;
 CREATE TRIGGER reject_compliance_incident BEFORE INSERT ON incidents FOR EACH ROW EXECUTE FUNCTION reject_compliance_incident();`)
	require.NoError(t, err)
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE state='accepted' AND processed_at IS NULL AND retry_at>now()"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_apps WHERE observation='present'"))
	_, err = f.pool.Exec(f.ctx, `DROP TRIGGER reject_compliance_incident ON incidents; UPDATE ios_compliance_scans SET retry_at=now();`)
	require.NoError(t, err)
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
	// Ended enrollment retires an episode accurately even when dev mode is on.
	SetDevMode(f.device, true)
	t.Cleanup(func() { SetDevMode(f.device, false) })
	_, err = f.pool.Exec(f.ctx, "UPDATE devices SET removed_at=now() WHERE id=$1", f.device)
	require.NoError(t, err)
	for n := 0; n < 2; n++ {
		_, err = reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NOT NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_events WHERE kind='monitoring_ended'"))
}
