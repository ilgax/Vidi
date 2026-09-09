//go:build integration

package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"howett.net/plist"
)

func readyComplianceRetry(t *testing.T, f incidentFixture) {
	t.Helper()
	_, err := f.pool.Exec(f.ctx, "UPDATE ios_compliance_scans SET retry_at=now()-interval '1 second',lease_until=NULL WHERE state IN ('prepared','pending','not_now')")
	require.NoError(t, err)
}

func TestIncidentsPostgresIOSComplianceAPNsStructuredFailure(t *testing.T) {
	for _, status := range []int{200, 207} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f, _ := newComplianceFixture(t)
			nano := newNanoComplianceFixture(t, false)
			f.complianceRule(t, f.device, "com.one.app", "One")
			cmd := f.prepareCompliance(t, f.device)
			_, err := f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET due_since=now()-interval '20 minutes' WHERE device_id=$1", f.device)
			require.NoError(t, err)
			var enqueues, nudges atomic.Int32
			var successfulNudge atomic.Bool
			handlerErrors := make(chan error, 10)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					enqueues.Add(1)
					// Mirror NanoMDM's transactional queue commit before reporting push_error.
					_, err := nano.writer.Exec(context.Background(), `INSERT INTO devices(id,authenticate,authenticate_at) VALUES($1,'test',now());
     INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES($1,$1,'Device','test','test','00',now());
     INSERT INTO commands(command_uuid,request_type,command) VALUES($2,'InstalledApplicationList',$3);
     INSERT INTO enrollment_queue(id,command_uuid) VALUES($1,$2);`, pgx.QueryExecModeSimpleProtocol, cmd.EnrollmentID, cmd.CommandUUID.String(), cmd.Plist)
					if err != nil {
						handlerErrors <- err
						w.WriteHeader(500)
						return
					}
				} else {
					nudges.Add(1)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				field := "push_error"
				value := `"test APNs failure, never copied into incident details"`
				if successfulNudge.Load() {
					field = "push_result"
					value = `{"status_code":200}`
				}
				_, _ = fmt.Fprintf(w, `{"status":{%q:{%q:%s}}}`, cmd.EnrollmentID, field, value)
			}))
			defer server.Close()
			oldURL := nanomdmApiUrl
			nanomdmApiUrl = server.URL
			t.Cleanup(func() { nanomdmApiUrl = oldURL })
			require.NoError(t, dispatchComplianceCommands(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE command_uuid=$1 AND state='pending' AND technical_failure", cmd.CommandUUID))
			require.NoError(t, ReconcileSystemIncidents(f.ctx))
			deliveries := f.count(t, "SELECT count(*) FROM incident_deliveries")
			require.Equal(t, 1, deliveries)
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE dev_severity='critical' AND type='mdm_pipeline_failure'"))
			for i := 0; i < 3; i++ {
				readyComplianceRetry(t, f)
				require.NoError(t, dispatchComplianceCommands(f.ctx))
				require.NoError(t, ReconcileSystemIncidents(f.ctx))
			}
			require.EqualValues(t, 1, enqueues.Load())
			require.EqualValues(t, 3, nudges.Load())
			require.Equal(t, deliveries, f.count(t, "SELECT count(*) FROM incident_deliveries"))
			successfulNudge.Store(true)
			readyComplianceRetry(t, f)
			require.NoError(t, dispatchComplianceCommands(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE technical_failure AND response_at IS NULL"))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE last_success_at IS NOT NULL"))
			require.NoError(t, ReconcileSystemIncidents(f.ctx))
			require.Equal(t, deliveries, f.count(t, "SELECT count(*) FROM incident_deliveries"))
			observed := time.Now().UTC()
			report := nano.result(t, cmd, &observed)
			require.NoError(t, acceptComplianceReport(f.ctx, cmd, report))
			require.NoError(t, projectComplianceResults(f.ctx))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE technical_failure"))
			require.NoError(t, ReconcileSystemIncidents(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE healthy_since IS NOT NULL"))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents WHERE details::text LIKE '%APNs failure%'"))
			close(handlerErrors)
			for err := range handlerErrors {
				require.NoError(t, err)
			}
		})
	}
}

func TestIncidentsPostgresIOSComplianceAPNsAcknowledgementRace(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("already_queued_%t", queued), func(t *testing.T) { testComplianceAPNsAcknowledgementRace(t, queued) })
	}
}

func testComplianceAPNsAcknowledgementRace(t *testing.T, queued bool) {
	f, _ := newComplianceFixture(t)
	nano := newNanoComplianceFixture(t, false)
	f.complianceRule(t, f.device, "com.one.app", "One")
	cmd := f.prepareCompliance(t, f.device)
	if queued {
		nano.queue(t, cmd)
	}
	raw, err := plist.Marshal(map[string]any{"CommandUUID": cmd.CommandUUID.String(), "Status": "Acknowledged", "InstalledApplicationList": []any{}}, plist.XMLFormat)
	require.NoError(t, err)
	webhook := complianceWebhookPayload(t, cmd)
	handlerErrors := make(chan error, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !queued {
			_, err := nano.writer.Exec(f.ctx, `INSERT INTO devices(id,authenticate,authenticate_at) VALUES($1,'test',now());
 INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES($1,$1,'Device','test','test','00',now());
 INSERT INTO commands(command_uuid,request_type,command) VALUES($2,'InstalledApplicationList',$3);
 INSERT INTO enrollment_queue(id,command_uuid) VALUES($1,$2);`, pgx.QueryExecModeSimpleProtocol, cmd.EnrollmentID, cmd.CommandUUID.String(), cmd.Plist)
			if err != nil {
				handlerErrors <- err
				w.WriteHeader(500)
				return
			}
		}
		_, err := nano.writer.Exec(f.ctx, `INSERT INTO command_results(id,command_uuid,status,result) VALUES($1,$2,'Acknowledged',$3)`, cmd.EnrollmentID, cmd.CommandUUID.String(), string(raw))
		if err == nil {
			err = handleAcknowledge(f.ctx, webhook, cmd.EnrollmentID)
		}
		if err != nil {
			handlerErrors <- err
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"push_error":"test late push failure"}`))
	}))
	defer server.Close()
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = server.URL
	t.Cleanup(func() { nanomdmApiUrl = oldURL })
	require.NoError(t, dispatchComplianceCommands(f.ctx))
	close(handlerErrors)
	for err := range handlerErrors {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE state='accepted' AND NOT technical_failure AND observed_at IS NOT NULL"))
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE state='retired' AND NOT technical_failure"))
}

func TestIncidentsPostgresIOSComplianceAPNsPartialFailureContract(t *testing.T) {
	for _, body := range []string{`{"status":{"device":{"command_error":"rejected"}}}`, `{"status":{"device":null}}`, `{"status":{}}`, `not-json`} {
		t.Run(body, func(t *testing.T) {
			f, _ := newComplianceFixture(t)
			nano := newNanoComplianceFixture(t, false)
			f.complianceRule(t, f.device, "com.one.app", "One")
			cmd := f.prepareCompliance(t, f.device)
			nano.queue(t, cmd)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(207); _, _ = w.Write([]byte(body)) }))
			defer server.Close()
			oldURL := nanomdmApiUrl
			nanomdmApiUrl = server.URL
			t.Cleanup(func() { nanomdmApiUrl = oldURL })
			_, err := nudgeComplianceCommand(f.ctx, cmd.EnrollmentID)
			require.Error(t, err)
			_, err = nanoEnqueueRaw(f.ctx, cmd.EnrollmentID, []byte(cmd.Plist))
			require.Error(t, err)
			require.NoError(t, dispatchComplianceCommands(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE state='pending' AND technical_failure AND command_uuid=$1", cmd.CommandUUID))
		})
	}
}
