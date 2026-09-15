//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"core/internal/db"
)

func TestIncidentsPostgresIOSComplianceRemoteQueueAndSystemRecovery(t *testing.T) {
	f, _ := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.one.app", "One")
	cmd := f.prepareCompliance(t, f.device)
	_, err := f.pool.Exec(f.ctx, `CREATE TABLE vidi_app_compliance_queue(id text,command_uuid text,active boolean,status text,result text,result_observed_at timestamptz DEFAULT now(),compliance_clock_started_at timestamptz DEFAULT '2000-01-01');
 UPDATE ios_compliance_enrollments SET due_since=now()-interval '20 minutes';`)
	require.NoError(t, err)
	originalPool := db.NanoMDMPool
	db.NanoMDMPool = f.pool
	t.Cleanup(func() { db.NanoMDMPool = originalPool })
	var enqueues, pushes atomic.Int32
	handlerErrors := make(chan error, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/enqueue/") {
			enqueues.Add(1)
			// Emulate remote commit followed by a lost/failed HTTP response.
			_, err := f.pool.Exec(f.ctx, "INSERT INTO vidi_app_compliance_queue(id,command_uuid,active,status,result) VALUES($1,$2,true,NULL,NULL)", f.device.String(), cmd.CommandUUID.String())
			if err != nil {
				handlerErrors <- err
			}
			w.WriteHeader(500)
			return
		}
		pushes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"no_push":false}`))
	}))
	defer server.Close()
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = server.URL
	t.Cleanup(func() { nanomdmApiUrl = oldURL })
	require.NoError(t, dispatchComplianceCommands(f.ctx))
	require.EqualValues(t, 1, enqueues.Load())
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE technical_failure"))
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='mdm_pipeline_failure' AND dev_severity='critical'"))
	deliveries := f.count(t, "SELECT count(*) FROM incident_deliveries")
	_, err = f.pool.Exec(f.ctx, "UPDATE ios_compliance_scans SET retry_at=now(),lease_until=NULL")
	require.NoError(t, err)
	require.NoError(t, dispatchComplianceCommands(f.ctx))
	require.EqualValues(t, 1, enqueues.Load())
	require.EqualValues(t, 1, pushes.Load())
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE technical_failure"))
	_, err = f.pool.Exec(f.ctx, `INSERT INTO mdm_commands(id,device_id,purpose,request_type,state,command_uuid,created_at) VALUES($1,$2,'ios:InstalledAppList','InstalledApplicationList','acknowledged',$3,now())`, uuid.New(), f.device, uuid.New())
	require.NoError(t, err)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, deliveries, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='mdm_pipeline_failure' AND dev_severity='critical' AND healthy_since IS NULL"))
	raw := []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CommandUUID</key><string>` + cmd.CommandUUID.String() + `</string><key>Status</key><string>Acknowledged</string><key>InstalledApplicationList</key><array/></dict></plist>`)
	_, err = f.pool.Exec(f.ctx, "UPDATE vidi_app_compliance_queue SET status='Acknowledged',result=$1", string(raw))
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, "UPDATE ios_compliance_scans SET retry_at=now(),lease_until=NULL")
	require.NoError(t, err)
	require.NoError(t, dispatchComplianceCommands(f.ctx))
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE last_success_at IS NOT NULL"))
	evidence, err := complianceSystemEvidence(f.ctx)
	require.NoError(t, err)
	require.Empty(t, evidence)
	require.NoError(t, ReconcileSystemIncidents(f.ctx))
	require.Equal(t, deliveries, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	// A terminal but malformed remote report must release the local pending
	// slot for a fresh command, without claiming success or nudging it forever.
	broken := f.prepareCompliance(t, f.device)
	_, err = f.pool.Exec(f.ctx, "INSERT INTO vidi_app_compliance_queue(id,command_uuid,active,status,result) VALUES($1,$2,true,'Acknowledged',$3)", f.device.String(), broken.CommandUUID.String(), "malformed")
	require.NoError(t, err)
	require.NoError(t, dispatchComplianceCommands(f.ctx))
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE command_uuid=$1 AND state='failed' AND technical_failure", broken.CommandUUID))
	require.EqualValues(t, 1, enqueues.Load())
	require.EqualValues(t, 1, pushes.Load())
	close(handlerErrors)
	for err := range handlerErrors {
		require.NoError(t, err)
	}
}

func TestIncidentsPostgresIOSComplianceVisibilityErrorsAndSeedRotation(t *testing.T) {
	f, _ := newComplianceFixture(t)
	f.complianceRule(t, f.device, "com.one.app", "One")
	cmd := f.prepareCompliance(t, f.device)
	require.NoError(t, acceptTestComplianceReport(f.ctx, cmd, commandReport{CommandUUID: cmd.CommandUUID.String(), Status: "NotNow"}))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE response_at IS NOT NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_commands WHERE state='not_now'"))
	_, err := f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET visibility='limited' WHERE device_id=$1", f.device)
	require.NoError(t, err)
	f.reportCompliance(t, cmd)
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_compliance_enrollments WHERE last_success_at IS NOT NULL"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_apps WHERE observation='unknown'"))
	malformed := f.prepareCompliance(t, f.device)
	require.NoError(t, acceptTestComplianceReport(f.ctx, malformed, commandReport{CommandUUID: malformed.CommandUUID.String(), Status: "Acknowledged"}))
	require.NoError(t, projectComplianceResults(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM ios_compliance_scans WHERE technical_failure AND state='failed'"))
	router := chi.NewRouter()
	router.Post("/api/teacher/devices/{id}/ios/compliance/secret", HandleIOSComplianceSecret)
	request := func(action string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/teacher/devices/"+f.device.String()+"/ios/compliance/secret", strings.NewReader(`{"action":"`+action+`","confirmed":true}`))
		req = req.WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: f.dev, Role: "dev", ActorID: f.dev, ActorRole: "dev"}))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	before := request("reveal")
	require.Equal(t, 200, before.Code, before.Body.String())
	var decoded struct {
		Data struct {
			Seed string `json:"seed"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(before.Body.Bytes(), &decoded))
	require.NotEmpty(t, decoded.Data.Seed)
	view, err := loadComplianceView(f.ctx, f.device, true)
	require.NoError(t, err)
	projection, err := json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(projection), decoded.Data.Seed)
	oldFingerprint := view.SeedFingerprint
	var oldGeneration uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT generation FROM ios_compliance_enrollments WHERE device_id=$1", f.device).Scan(&oldGeneration))
	slot := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	_, err = f.pool.Exec(f.ctx, "UPDATE ios_compliance_enrollments SET slot_at=$2 WHERE device_id=$1", f.device, slot)
	require.NoError(t, err)
	rotated := request("rotate")
	require.Equal(t, 200, rotated.Code, rotated.Body.String())
	view, err = loadComplianceView(f.ctx, f.device, true)
	require.NoError(t, err)
	require.NotEqual(t, oldFingerprint, view.SeedFingerprint)
	var generation uuid.UUID
	var retainedSlot time.Time
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT generation,slot_at FROM ios_compliance_enrollments WHERE device_id=$1", f.device).Scan(&generation, &retainedSlot))
	require.Equal(t, oldGeneration, generation)
	require.True(t, slot.Equal(retainedSlot))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM audit_events"))
	_, err = f.pool.Exec(f.ctx, "DROP TABLE audit_events")
	require.NoError(t, err)
	denied := request("reveal")
	require.Equal(t, 503, denied.Code)
	require.NotContains(t, denied.Body.String(), "seed")
}
