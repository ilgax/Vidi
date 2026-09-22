//go:build integration

package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"howett.net/plist"
)

type nanoComplianceFixture struct {
	writer, reader *pgxpool.Pool
	clock          time.Time
}

// The verbatim v0.9.0 schema has TEXT results, TIMESTAMP updated_at and the
// actual constraints/triggers. The Core connection has only view/column grants.
func newNanoComplianceFixture(t *testing.T, legacyView bool) nanoComplianceFixture {
	t.Helper()
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	schema := "nano_compliance_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	role := schema + "_reader"
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema+"; CREATE ROLE "+role+" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;")
	require.NoError(t, err)
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC" // Same explicit writer DSN as Compose.
	writer, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	original := db.NanoMDMPool
	var reader *pgxpool.Pool
	t.Cleanup(func() {
		db.NanoMDMPool = original
		if reader != nil {
			reader.Close()
		}
		writer.Close()
		_, e := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE; DROP ROLE "+role)
		if e != nil {
			t.Error(e)
		}
		admin.Close()
	})
	ddl, err := os.ReadFile("testdata/nanomdm-v0.9.0-schema.sql")
	require.NoError(t, err)
	_, err = writer.Exec(ctx, string(ddl))
	require.NoError(t, err)
	_, err = writer.Exec(ctx, `CREATE TABLE nanomdm_schema_meta(version text PRIMARY KEY,installed_at timestamptz DEFAULT now()); INSERT INTO nanomdm_schema_meta(version) VALUES('v0.9.0');`)
	require.NoError(t, err)
	if legacyView {
		_, err = writer.Exec(ctx, `CREATE VIEW vidi_app_compliance_queue AS SELECT q.id,c.command_uuid,q.active,r.status,r.result FROM enrollment_queue q JOIN commands c ON c.command_uuid=q.command_uuid LEFT JOIN command_results r ON r.id=q.id AND r.command_uuid=q.command_uuid WHERE c.request_type='InstalledApplicationList'`)
		require.NoError(t, err)
	}
	script, err := os.ReadFile("../../../mdm/init-db.sh")
	require.NoError(t, err)
	upgrade := strings.Split(strings.Split(string(script), "-- BEGIN COMPLIANCE RESULT CLOCK")[1], "-- END COMPLIANCE RESULT CLOCK")[0]
	_, err = writer.Exec(ctx, upgrade)
	require.NoError(t, err)
	var clock time.Time
	require.NoError(t, writer.QueryRow(ctx, "SELECT compliance_clock_started_at FROM nanomdm_schema_meta").Scan(&clock))
	_, err = writer.Exec(ctx, upgrade)
	require.NoError(t, err)
	var repeated time.Time
	require.NoError(t, writer.QueryRow(ctx, "SELECT compliance_clock_started_at FROM nanomdm_schema_meta").Scan(&repeated))
	require.True(t, clock.Equal(repeated))
	recovery := strings.Split(strings.Split(string(script), "-- BEGIN DEVICE OPERATION RECOVERY")[1], "-- END DEVICE OPERATION RECOVERY")[0]
	_, err = writer.Exec(ctx, recovery)
	require.NoError(t, err)
	_, err = writer.Exec(ctx, `GRANT SELECT ON vidi_device_operation_queue TO `+pgx.Identifier{role}.Sanitize())
	require.NoError(t, err)
	// Model a deployment that established the UTC contract yesterday.
	clock = time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Microsecond)
	_, err = writer.Exec(ctx, "UPDATE nanomdm_schema_meta SET compliance_clock_started_at=$1", clock)
	require.NoError(t, err)
	_, err = writer.Exec(ctx, "REVOKE ALL ON SCHEMA "+schema+" FROM PUBLIC; GRANT USAGE ON SCHEMA "+schema+" TO "+role+"; GRANT SELECT (id,identity_cert) ON devices TO "+role+"; GRANT SELECT ON vidi_app_compliance_queue TO "+role)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["timezone"] = "America/Los_Angeles" // Reader timezone must not reinterpret writer data.
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE "+role); return err }
	reader, err = pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	db.NanoMDMPool = reader
	for _, table := range []string{"commands", "command_results", "push_certs", "nanomdm_schema_meta"} {
		var allowed bool
		require.NoError(t, reader.QueryRow(ctx, "SELECT has_table_privilege(current_user,$1,'SELECT')", schema+"."+table).Scan(&allowed))
		require.False(t, allowed, table)
	}
	var allowed bool
	require.NoError(t, reader.QueryRow(ctx, "SELECT has_column_privilege(current_user,$1,'identity_cert','SELECT')", schema+".devices").Scan(&allowed))
	require.True(t, allowed)
	var writerZone, readerZone string
	require.NoError(t, writer.QueryRow(ctx, "SHOW timezone").Scan(&writerZone))
	require.NoError(t, reader.QueryRow(ctx, "SHOW timezone").Scan(&readerZone))
	require.Equal(t, "UTC", writerZone)
	require.Equal(t, "America/Los_Angeles", readerZone)
	return nanoComplianceFixture{writer, reader, clock}
}

func (n nanoComplianceFixture) queue(t *testing.T, cmd mdmCommandRow) {
	t.Helper()
	ctx := context.Background()
	_, err := n.writer.Exec(ctx, `INSERT INTO devices(id,authenticate,authenticate_at) VALUES($1,'test',now()) ON CONFLICT DO NOTHING`, cmd.EnrollmentID)
	require.NoError(t, err)
	_, err = n.writer.Exec(ctx, `INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES($1,$1,'Device','test','test','00',now()) ON CONFLICT DO NOTHING`, cmd.EnrollmentID)
	require.NoError(t, err)
	_, err = n.writer.Exec(ctx, `INSERT INTO commands(command_uuid,request_type,command) VALUES($1,'InstalledApplicationList',$2) ON CONFLICT DO NOTHING`, cmd.CommandUUID.String(), cmd.Plist)
	require.NoError(t, err)
	_, err = n.writer.Exec(ctx, `INSERT INTO enrollment_queue(id,command_uuid) VALUES($1,$2) ON CONFLICT DO NOTHING`, cmd.EnrollmentID, cmd.CommandUUID.String())
	require.NoError(t, err)
}

func (n nanoComplianceFixture) result(t *testing.T, cmd mdmCommandRow, observed any, apps ...reportedApp) commandReport {
	t.Helper()
	n.queue(t, cmd)
	if apps == nil {
		apps = []reportedApp{}
	}
	raw, err := plist.Marshal(map[string]any{"CommandUUID": cmd.CommandUUID.String(), "Status": "Acknowledged", "UDID": cmd.EnrollmentID, "InstalledApplicationList": apps}, plist.XMLFormat)
	require.NoError(t, err)
	// INSERT with an explicit timestamp simulates an earlier StoreCommandReport
	// receipt. No trigger is disabled or replaced; updates use the real trigger.
	_, err = n.writer.Exec(context.Background(), `INSERT INTO command_results(id,command_uuid,status,result,updated_at) VALUES($1,$2,'Acknowledged',$3,$4)`, cmd.EnrollmentID, cmd.CommandUUID.String(), string(raw), observed)
	require.NoError(t, err)
	report, err := parseCommandReport(base64.StdEncoding.EncodeToString(raw))
	require.NoError(t, err)
	return report
}

func ageComplianceScan(t *testing.T, f incidentFixture, cmd mdmCommandRow, at time.Time) {
	t.Helper()
	_, err := f.pool.Exec(f.ctx, `UPDATE ios_compliance_scans SET prepared_at=$2,scheduled_at=$2,dispatched_at=$2 WHERE command_uuid=$1`, cmd.CommandUUID, at)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_compliance_apps SET applicable_since=$2 WHERE device_id=$1`, cmd.DeviceID, at.Add(-time.Hour))
	require.NoError(t, err)
}

func TestIncidentsPostgresIOSComplianceRecoveredReceiptAge(t *testing.T) {
	for _, positive := range []bool{false, true} {
		t.Run(fmt.Sprint(positive), func(t *testing.T) {
			f, keys := newComplianceFixture(t)
			nano := newNanoComplianceFixture(t, false)
			f.complianceRule(t, f.device, "com.one.app", "One")
			first := f.prepareCompliance(t, f.device)
			f.reportCompliance(t, first, reportedApp{Identifier: "com.one.app"})
			if positive {
				clean := f.prepareCompliance(t, f.device)
				f.reportCompliance(t, clean)
			}
			cmd := f.prepareCompliance(t, f.device)
			now := time.Now().UTC()
			observed := now.Add(-35 * time.Minute).Truncate(time.Microsecond)
			ageComplianceScan(t, f, cmd, now.Add(-40*time.Minute))
			_, err := f.pool.Exec(f.ctx, `UPDATE ios_compliance_enrollments SET due_since=$2,follow_up=false,slot_at=$3,last_hour=$4,slot_handled=false WHERE device_id=$1`, f.device, now.Add(-30*time.Minute), now.Add(20*time.Minute), now.Unix()/3600)
			require.NoError(t, err)
			apps := []reportedApp{}
			if positive {
				apps = append(apps, reportedApp{Identifier: "com.one.app"})
			}
			report := nano.result(t, cmd, &observed, apps...)
			require.NoError(t, dispatchComplianceCommands(f.ctx))
			require.NoError(t, projectComplianceResults(f.ctx))
			var stored, accepted, processed time.Time
			require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT observed_at,response_at,processed_at FROM ios_compliance_scans WHERE command_uuid=$1`, cmd.CommandUUID).Scan(&stored, &accepted, &processed))
			require.True(t, observed.Equal(stored))
			require.True(t, accepted.Sub(stored) > 34*time.Minute)
			require.False(t, processed.Before(accepted))
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_compliance_scans WHERE command_uuid=$1 AND result IS NOT NULL`, cmd.CommandUUID))
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_compliance_enrollments WHERE device_id=$1 AND follow_up AND due_since IS NOT NULL`, f.device))
			expected := 1
			if positive {
				expected = 0
			}
			require.Equal(t, expected, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL AND type=$1", iosComplianceIncident))
			view, err := loadComplianceView(f.ctx, f.device, false)
			require.NoError(t, err)
			require.Equal(t, "overdue", view.Freshness)
			require.True(t, view.LastSuccessfulAt == nil || view.LastSuccessfulAt.Before(accepted))
			// Duplicates/restarts cannot rewrite the receipt or request more follow-ups.
			require.NoError(t, acceptComplianceReport(f.ctx, cmd, report))
			require.NoError(t, projectComplianceResults(f.ctx))
			var same time.Time
			require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT observed_at FROM ios_compliance_scans WHERE command_uuid=$1", cmd.CommandUUID).Scan(&same))
			require.True(t, same.Equal(observed))
			before := f.count(t, "SELECT count(*) FROM ios_compliance_scans")
			for i := 0; i < 3; i++ {
				_, err = f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET reconcile_at=now()-interval '1 second' WHERE device_id=$1", f.device)
				require.NoError(t, err)
				_, err = reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
				require.NoError(t, err)
			}
			require.Equal(t, before+1, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE state='prepared'"))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE device_id=$1 AND follow_up", f.device))
		})
	}
}

func TestIncidentsPostgresIOSComplianceRecentReceiptAndDuplicateOrder(t *testing.T) {
	for _, webhookFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(webhookFirst), func(t *testing.T) {
			f, _ := newComplianceFixture(t)
			nano := newNanoComplianceFixture(t, true)
			f.complianceRule(t, f.device, "com.one.app", "One")
			cmd := f.prepareCompliance(t, f.device)
			webhook := complianceHTTPWebhook(t, f, cmd)
			now := time.Now().UTC()
			observed := now.Add(-time.Minute).Truncate(time.Microsecond)
			ageComplianceScan(t, f, cmd, now.Add(-45*time.Minute))
			// Genuinely late execution can satisfy a newer obligation with current scope.
			_, err := f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET due_since=$2,follow_up=true WHERE device_id=$1", f.device, now.Add(-2*time.Minute))
			require.NoError(t, err)
			report := nano.result(t, cmd, &observed, reportedApp{Identifier: "com.one.app"})
			if webhookFirst {
				webhook(reportedApp{Identifier: "com.one.app"})
			} else {
				require.NoError(t, dispatchComplianceCommands(f.ctx))
			}
			// Rollback projection once, then replay it after an apparent process restart.
			_, err = f.pool.Exec(f.ctx, `CREATE FUNCTION fail_receipt_projection() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$; CREATE TRIGGER fail_receipt_projection BEFORE INSERT ON incidents FOR EACH ROW EXECUTE FUNCTION fail_receipt_projection()`)
			require.NoError(t, err)
			require.NoError(t, projectComplianceResults(f.ctx))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents"))
			_, err = f.pool.Exec(f.ctx, `DROP TRIGGER fail_receipt_projection ON incidents; UPDATE ios_compliance_scans SET retry_at=now()`)
			require.NoError(t, err)
			webhook(reportedApp{Identifier: "com.one.app"})
			require.NoError(t, dispatchComplianceCommands(f.ctx))
			require.NoError(t, projectComplianceResults(f.ctx))
			var success, detected time.Time
			require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT last_success_at FROM ios_compliance_enrollments WHERE device_id=$1", f.device).Scan(&success))
			require.True(t, success.Equal(observed))
			require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT last_detected_at FROM ios_compliance_apps WHERE device_id=$1", f.device).Scan(&detected))
			require.True(t, detected.Equal(observed))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_observation_receipts"))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE device_id=$1 AND due_since IS NULL AND NOT follow_up", f.device))
			// NanoMDM's update trigger may restamp a repeated upstream write. The
			// already accepted Core source must nevertheless remain immutable.
			_, err = nano.writer.Exec(f.ctx, "UPDATE command_results SET result=result WHERE command_uuid=$1", cmd.CommandUUID.String())
			require.NoError(t, err)
			require.NoError(t, acceptComplianceReport(f.ctx, cmd, report))
			var immutable time.Time
			require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT observed_at FROM ios_compliance_scans WHERE command_uuid=$1", cmd.CommandUUID).Scan(&immutable))
			require.True(t, immutable.Equal(observed))
			// Replay an older sequence after a newer valid absence; the watermark wins.
			clean := f.prepareCompliance(t, f.device)
			f.reportCompliance(t, clean)
			_, err = f.pool.Exec(f.ctx, "UPDATE ios_compliance_scans SET state='accepted',processed_at=NULL,retry_at=now() WHERE command_uuid=$1", cmd.CommandUUID)
			require.NoError(t, err)
			require.NoError(t, projectComplianceResults(f.ctx))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents WHERE resolved_at IS NULL"))
		})
	}
}

func TestIncidentsPostgresIOSComplianceRecoveryNewHourlyObligation(t *testing.T) {
	f, keys := newComplianceFixture(t)
	nano := newNanoComplianceFixture(t, false)
	f.complianceRule(t, f.device, "com.one.app", "One")
	cmd := f.prepareCompliance(t, f.device)
	now := time.Now().UTC()
	observed := now.Add(-3 * time.Minute).Truncate(time.Microsecond)
	ageComplianceScan(t, f, cmd, now.Add(-10*time.Minute))
	// An older unmet obligation remains overdue. A newer independent slot
	// became due after the stored receipt, before the scheduler ran again.
	_, err := f.pool.Exec(f.ctx, `UPDATE ios_compliance_enrollments SET due_since=$2,required_at=$2,slot_at=$3,slot_handled=false,follow_up=false WHERE device_id=$1`, f.device, now.Add(-9*time.Minute), now.Add(-time.Minute))
	require.NoError(t, err)
	nano.result(t, cmd, &observed)
	require.NoError(t, dispatchComplianceCommands(f.ctx))
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_apps WHERE observation='absent'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE device_id=$1 AND last_success_at IS NULL AND follow_up AND required_at>due_since AND slot_handled", f.device))
	for i := 0; i < 3; i++ {
		_, err = f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET reconcile_at=now()-interval '1 second' WHERE device_id=$1", f.device)
		require.NoError(t, err)
		_, err = reconcileNextComplianceEnrollment(f.ctx, keys, time.Now().UTC())
		require.NoError(t, err)
	}
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM ios_compliance_scans"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE state='prepared'"))
}

func TestIncidentsPostgresIOSComplianceUntrustedReceiptTimes(t *testing.T) {
	for _, kind := range []string{"null", "infinity", "future", "before_dispatch", "before_contract", "newer_due"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := newComplianceFixture(t)
			nano := newNanoComplianceFixture(t, false)
			f.complianceRule(t, f.device, "com.one.app", "One")
			cmd := f.prepareCompliance(t, f.device)
			now := time.Now().UTC()
			at := now.Add(-time.Minute).Truncate(time.Microsecond)
			var observed any = &at
			ageComplianceScan(t, f, cmd, now.Add(-3*time.Minute))
			switch kind {
			case "null":
				observed = nil
			case "infinity":
				observed = pgtype.Timestamp{InfinityModifier: pgtype.Infinity, Valid: true}
			case "future":
				at = now.Add(time.Hour)
			case "before_dispatch":
				at = now.Add(-10 * time.Minute)
			case "before_contract":
				ageComplianceScan(t, f, cmd, nano.clock.Add(-time.Minute))
			case "newer_due":
				_, err := f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET due_since=$2 WHERE device_id=$1", f.device, now.Add(-30*time.Second))
				require.NoError(t, err)
			}
			report := nano.result(t, cmd, observed)
			require.NoError(t, acceptComplianceReport(f.ctx, cmd, report))
			require.NoError(t, projectComplianceResults(f.ctx))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE last_success_at IS NOT NULL"))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_apps WHERE observation='absent'"))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE device_id=$1 AND follow_up", f.device))
			if kind != "newer_due" {
				require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE observed_at IS NULL"))
			}
		})
	}
}

// Exercise the actual webhook adapter as well as direct source tests.
func complianceWebhookPayload(t *testing.T, cmd mdmCommandRow, apps ...reportedApp) []byte {
	t.Helper()
	if apps == nil {
		apps = []reportedApp{}
	}
	raw, err := plist.Marshal(map[string]any{"CommandUUID": cmd.CommandUUID.String(), "Status": "Acknowledged", "InstalledApplicationList": apps}, plist.XMLFormat)
	require.NoError(t, err)
	payload, err := json.Marshal(map[string]any{"topic": "mdm.Connect", "acknowledge_event": map[string]any{"command_uuid": cmd.CommandUUID.String(), "status": "Acknowledged", "raw_payload": base64.StdEncoding.EncodeToString(raw), "ids": map[string]string{"id": cmd.EnrollmentID}}})
	require.NoError(t, err)
	return payload
}

func complianceHTTPWebhook(t *testing.T, f incidentFixture, cmd mdmCommandRow) func(...reportedApp) {
	t.Helper()
	originalPool, originalKey := db.Pool, nanomdmWebhookKey
	db.Pool, nanomdmWebhookKey = f.pool, "disposable-webhook-test-key"
	// Model the independent bootstrap worker already running; exercise the
	// actual signed HTTP webhook, contact and acknowledgement paths here.
	key := iosPostEnrollmentKey{deviceID: cmd.DeviceID, enrollmentID: cmd.EnrollmentID}
	iosPostEnrollmentInFlight.Store(key, struct{}{})
	t.Cleanup(func() { db.Pool, nanomdmWebhookKey = originalPool, originalKey; iosPostEnrollmentInFlight.Delete(key) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { HandleMdmEvent(w, r.WithContext(f.ctx)) }))
	t.Cleanup(server.Close)
	return func(apps ...reportedApp) {
		body := complianceWebhookPayload(t, cmd, apps...)
		mac := hmac.New(sha256.New, []byte(nanomdmWebhookKey))
		_, err := mac.Write(body)
		require.NoError(t, err)
		req, err := http.NewRequestWithContext(f.ctx, http.MethodPost, server.URL, bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("X-Hmac-Signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		response, err := server.Client().Do(req)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Equal(t, http.StatusOK, response.StatusCode)
	}
}
