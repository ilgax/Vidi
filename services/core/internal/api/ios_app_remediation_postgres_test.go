//go:build integration

package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"howett.net/plist"
)

const remediationTestBundle = "com.example.app"

func newRemediationFixture(t *testing.T) incidentFixture {
	f, _ := newComplianceFixture(t)
	_, err := f.pool.Exec(f.ctx, `UPDATE devices SET os_version='17.4';INSERT INTO system_settings VALUES('ios_app_remediation','"enabled"')`)
	require.NoError(t, err)
	f.complianceRule(t, f.device, remediationTestBundle, "Example")
	cmd := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, cmd, reportedApp{Identifier: remediationTestBundle})
	return f
}
func (f incidentFixture) rem(t *testing.T) IOSAppRemediation {
	t.Helper()
	r, err := scanRemediation(f.pool.QueryRow(f.ctx, `SELECT `+remediationColumns+` FROM ios_app_remediations WHERE device_id=$1 ORDER BY started_at DESC LIMIT 1`, f.device))
	require.NoError(t, err)
	return r
}
func (f incidentFixture) remCommand(t *testing.T) mdmCommandRow {
	t.Helper()
	r := f.rem(t)
	require.NotNil(t, r.Command)
	cmd, err := lookupCommandByUUID(f.ctx, r.Command.String())
	require.NoError(t, err)
	return cmd
}
func (f incidentFixture) remReport(t *testing.T, cmd mdmCommandRow, fields map[string]any) {
	t.Helper()
	fields["CommandUUID"] = cmd.CommandUUID.String()
	if _, ok := fields["Status"]; !ok {
		fields["Status"] = "Acknowledged"
	}
	raw, err := plist.Marshal(fields, plist.XMLFormat)
	require.NoError(t, err)
	report, err := parseCommandReport(base64.StdEncoding.EncodeToString(raw))
	require.NoError(t, err)
	now, clock := time.Now().UTC(), time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, acceptRemediationReportWithReceipt(f.ctx, cmd, report, complianceResultReceipt{&now, &clock}))
}
func (f incidentFixture) remConfirm(t *testing.T) {
	t.Helper()
	f.remReport(t, f.remCommand(t), map[string]any{"InstalledApplicationList": []any{map[string]any{"Identifier": remediationTestBundle, "Name": "Example", "Installing": false, "AppStoreVendable": true}}})
}
func (f incidentFixture) remTakeover(t *testing.T) mdmCommandRow {
	t.Helper()
	require.NoError(t, runRemediationPass(f.ctx))
	r := f.rem(t)
	if r.Command == nil {
		require.NoError(t, reconcileRemediation(f.ctx, r.ID))
	}
	f.remConfirm(t)
	require.Equal(t, "confirmed", f.rem(t).State)
	require.NoError(t, reconcileRemediation(f.ctx, r.ID))
	cmd := f.remCommand(t)
	require.Equal(t, "InstallApplication", cmd.RequestType)
	status, err := authorizeRemediationDelivery(f.ctx, cmd.CommandUUID, cmd.EnrollmentID)
	require.NoError(t, err)
	require.Equal(t, 204, status)
	return cmd
}
func (f incidentFixture) remReject(t *testing.T, cmd mdmCommandRow) {
	t.Helper()
	f.remReport(t, cmd, map[string]any{"Identifier": remediationTestBundle, "State": "ManagementRejected"})
}
func (f incidentFixture) remRequest(method, path, body string, role string, user uuid.UUID) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(withDBPool(r.Context(), f.pool), ctxTeacherKey{}, teacherCtx{ID: user, Role: role, ActorID: user, ActorRole: role})))
		})
	})
	router.Post("/devices/{id}/remediations/{episode}/retry", HandleRetryIOSAppRemoval)
	router.Put("/settings", HandleIOSAppRemediationSetting)
	router.Get("/settings", HandleIOSAppRemediationSetting)
	router.Put("/devices/{id}/settings", HandleIOSAppRemediationSetting)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rr
}

func TestIncidentsPostgresIOSAppRemediationRejectionsAndManual(t *testing.T) {
	f := newRemediationFixture(t)
	for n := 1; n <= 3; n++ {
		cmd := f.remTakeover(t)
		require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE device_id=$1 AND details->'app_compliance'->'remediation'->>'state'='management_requested' AND NOT requires_attention`, f.device))
		before := time.Now()
		f.remReject(t, cmd)
		f.remReject(t, cmd)
		r := f.rem(t)
		require.Equal(t, n, r.RejectionCount)
		if n < 3 {
			require.Equal(t, "rejected", r.State)
			require.NotNil(t, r.NextRetryAt)
			delay := 10 * time.Minute
			if n == 2 {
				delay = time.Hour
			}
			require.WithinDuration(t, before.Add(delay), *r.NextRetryAt, 3*time.Second)
			require.False(t, r.Exhausted)
			require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE requires_attention AND device_id=$1`, f.device))
			require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incident_deliveries`))
			require.NoError(t, reconcileRemediation(f.ctx, r.ID))
			require.Nil(t, f.rem(t).Command)
			_, err := f.pool.Exec(f.ctx, `UPDATE ios_app_remediations SET next_retry_at=now()-interval '1 second',reconcile_at=now() WHERE id=$1`, r.ID)
			require.NoError(t, err)
		} else {
			require.True(t, r.Exhausted)
			require.Equal(t, "exhausted", r.State)
			require.Nil(t, r.NextRetryAt)
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE requires_attention AND device_id=$1`, f.device))
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incident_deliveries WHERE audience='teacher'`))
			require.NoError(t, reconcileRemediation(f.ctx, r.ID))
			require.Nil(t, f.rem(t).Command)
		}
	}
	r := f.rem(t)
	path := fmt.Sprintf("/devices/%s/remediations/%s/retry", f.device, r.ID)
	require.Equal(t, 403, f.remRequest("POST", path, "", "teacher", f.other).Code)
	require.Equal(t, 202, f.remRequest("POST", path, "", "teacher", f.teacher).Code)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE device_id=$1 AND details->'app_compliance'->'remediation'->>'state'='confirming' AND details->'app_compliance'->'remediation'->>'retry_available'='false'`, f.device))
	require.Equal(t, 409, f.remRequest("POST", path, "", "teacher", f.teacher).Code)
	require.Equal(t, 3, f.rem(t).RejectionCount)
	require.True(t, f.rem(t).Exhausted)
	cmd := f.remTakeover(t)
	f.remReject(t, cmd)
	require.Equal(t, 4, f.rem(t).RejectionCount)
	require.True(t, f.rem(t).Exhausted)
	require.Nil(t, f.rem(t).NextRetryAt)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incident_deliveries WHERE audience='teacher'`))
}

func TestIncidentsPostgresIOSAppRemediationEligibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields map[string]any
		reason string
	}{
		{"not_vendable", map[string]any{"AppStoreVendable": false, "Installing": false}, "not_app_store_vendable"},
		{"unknown", map[string]any{"Installing": false}, "not_app_store_vendable"},
		{"installing", map[string]any{"AppStoreVendable": true, "Installing": true}, "installing"},
		{"marketplace", map[string]any{"AppStoreVendable": true, "Installing": false, "DistributorIdentifier": "com.market.store"}, "unsupported_distribution"},
		{"missing_installing", map[string]any{"AppStoreVendable": true}, "unknown_installation_state"},
		{"disappeared", nil, "app_disappeared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRemediationFixture(t)
			require.NoError(t, runRemediationPass(f.ctx))
			cmd := f.remCommand(t)
			require.Equal(t, "InstalledApplicationList", cmd.RequestType)
			var envelope map[string]any
			require.NoError(t, plistUnmarshal([]byte(cmd.Plist), &envelope))
			require.Equal(t, []any{remediationTestBundle}, envelope["Command"].(map[string]any)["Identifiers"])
			apps := []any{}
			if tc.fields != nil {
				tc.fields["Identifier"] = remediationTestBundle
				apps = append(apps, tc.fields)
			}
			f.remReport(t, cmd, map[string]any{"InstalledApplicationList": apps})
			require.Equal(t, "canceled", f.rem(t).State)
			require.Equal(t, tc.reason, f.rem(t).Reason)
			require.Equal(t, 0, f.count(t, `SELECT count(*) FROM mdm_commands WHERE request_type IN ('InstallApplication','RemoveApplication')`))
		})
	}
}

func TestIncidentsPostgresIOSAppRemediationRolloutAndPermanentPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, global, override string
		enabled                bool
	}{{"default", "disabled", "inherit", false}, {"canary", "disabled", "enabled", true}, {"device_disabled", "enabled", "disabled", false}, {"global", "enabled", "inherit", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRemediationFixture(t)
			_, err := f.pool.Exec(f.ctx, `UPDATE system_settings SET value=to_jsonb($1::text) WHERE key='ios_app_remediation'`, tc.global)
			require.NoError(t, err)
			_, err = f.pool.Exec(f.ctx, `INSERT INTO ios_app_remediation_devices VALUES($1,$2)`, f.device, tc.override)
			require.NoError(t, err)
			require.NoError(t, runRemediationPass(f.ctx))
			want := 0
			if tc.enabled {
				want = 1
			}
			require.Equal(t, want, f.count(t, `SELECT count(*) FROM ios_app_remediations`))
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_compliance_apps WHERE observation='present'`))
		})
	}
	t.Run("temporary", func(t *testing.T) {
		f := newRemediationFixture(t)
		_, err := f.pool.Exec(f.ctx, `UPDATE app_block_rules SET rule_type='temporary_block',config='{"duration_minutes":60,"until":"2099-01-01T00:00:00Z"}'`)
		require.NoError(t, err)
		require.NoError(t, runRemediationPass(f.ctx))
		require.Equal(t, 0, f.count(t, `SELECT count(*) FROM ios_app_remediations`))
		require.Equal(t, 0, f.count(t, `SELECT count(*) FROM mdm_commands WHERE request_type='RemoveApplication'`))
	})
	t.Run("teacher_setting", func(t *testing.T) {
		f := newRemediationFixture(t)
		require.Equal(t, 403, f.remRequest("PUT", "/settings", `{"value":"enabled"}`, "teacher", f.teacher).Code)
		require.Equal(t, 403, f.remRequest("PUT", "/devices/"+f.device.String()+"/settings", `{"value":"enabled"}`, "teacher", f.teacher).Code)
		require.Equal(t, 200, f.remRequest("PUT", "/settings", `{"value":"disabled"}`, "dev", f.dev).Code)
	})
}

func TestIncidentsPostgresIOSAppRemediationPolicyAndEvidenceRaces(t *testing.T) {
	for _, phase := range []string{"before_takeover", "outstanding", "managed", "before_remove"} {
		t.Run(phase, func(t *testing.T) {
			f := newRemediationFixture(t)
			var cmd mdmCommandRow
			if phase == "before_takeover" {
				require.NoError(t, runRemediationPass(f.ctx))
				f.remConfirm(t)
				require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
				cmd = f.remCommand(t)
			} else {
				cmd = f.remTakeover(t)
			}
			if phase == "managed" || phase == "before_remove" {
				f.remReport(t, cmd, map[string]any{"Identifier": remediationTestBundle, "State": "Managed"})
			}
			if phase == "before_remove" {
				require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
				f.remConfirm(t)
				require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
				cmd = f.remCommand(t)
				require.Equal(t, "RemoveApplication", cmd.RequestType)
			}
			_, err := f.pool.Exec(f.ctx, `DELETE FROM app_block_rules`)
			require.NoError(t, err)
			status, err := authorizeRemediationDelivery(f.ctx, cmd.CommandUUID, cmd.EnrollmentID)
			require.NoError(t, err)
			require.Equal(t, 410, status)
			f.remReport(t, cmd, map[string]any{"Identifier": remediationTestBundle, "State": "Managed"})
			require.Equal(t, "canceled", f.rem(t).State)
			require.Equal(t, "restriction_removed", f.rem(t).Reason)
			require.Nil(t, f.rem(t).NextRetryAt)
			require.Equal(t, 0, f.count(t, `SELECT count(*) FROM ios_app_remediation_commands WHERE kind='remove' AND delivered_at IS NOT NULL`))
		})
	}
	for _, phase := range []string{"takeover", "remove"} {
		t.Run("expired_"+phase, func(t *testing.T) {
			f := newRemediationFixture(t)
			require.NoError(t, runRemediationPass(f.ctx))
			f.remConfirm(t)
			require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
			cmd := f.remCommand(t)
			if phase == "remove" {
				f.remReport(t, cmd, map[string]any{"Identifier": remediationTestBundle, "State": "Managed"})
				require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
				f.remConfirm(t)
				require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
				cmd = f.remCommand(t)
			}
			_, err := f.pool.Exec(f.ctx, `UPDATE ios_app_remediations SET confirmation_at=now()-interval '121 seconds'`)
			require.NoError(t, err)
			status, err := authorizeRemediationDelivery(f.ctx, cmd.CommandUUID, cmd.EnrollmentID)
			require.NoError(t, err)
			require.Equal(t, 410, status)
			require.Nil(t, f.rem(t).Command)
			require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
			require.Equal(t, "InstalledApplicationList", f.remCommand(t).RequestType)
		})
	}
}

func TestIncidentsPostgresIOSAppRemediationRemovalAndReinstall(t *testing.T) {
	f := newRemediationFixture(t)
	takeover := f.remTakeover(t)
	f.remReport(t, takeover, map[string]any{"Identifier": remediationTestBundle, "State": "PromptingForManagement"})
	require.Equal(t, "awaiting_user", f.rem(t).State)
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	status := f.remCommand(t)
	require.Equal(t, "ManagedApplicationList", status.RequestType)
	f.remReport(t, status, map[string]any{"ManagedApplicationList": map[string]any{remediationTestBundle: map[string]any{"Status": "Managed"}}})
	require.Equal(t, "managed", f.rem(t).State)
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	require.Equal(t, "InstalledApplicationList", f.remCommand(t).RequestType)
	f.remConfirm(t)
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	remove := f.remCommand(t)
	require.Equal(t, "RemoveApplication", remove.RequestType)
	allowed, err := authorizeRemediationDelivery(f.ctx, remove.CommandUUID, remove.EnrollmentID)
	require.NoError(t, err)
	require.Equal(t, 204, allowed)
	f.remReport(t, remove, map[string]any{})
	require.Equal(t, "verifying_removal", f.rem(t).State)
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	f.remReport(t, f.remCommand(t), map[string]any{"InstalledApplicationList": []any{}})
	old := f.rem(t)
	require.Equal(t, "removed", old.State)
	require.NotNil(t, old.CompletedAt)
	require.NoError(t, runRemediationPass(f.ctx))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediations`))
	fresh := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, fresh, reportedApp{Identifier: remediationTestBundle})
	require.NoError(t, runRemediationPass(f.ctx))
	require.NotEqual(t, old.ID, f.rem(t).ID)
	require.Zero(t, f.rem(t).RejectionCount)
	f.remReject(t, takeover)
	require.Zero(t, f.rem(t).RejectionCount)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediations WHERE state='removed'`))
}

func TestIncidentsPostgresIOSAppRemediationNotNowAndGeneration(t *testing.T) {
	f := newRemediationFixture(t)
	cmd := f.remTakeover(t)
	f.remReport(t, cmd, map[string]any{"Status": "NotNow"})
	require.Zero(t, f.rem(t).RejectionCount)
	_, err := f.pool.Exec(f.ctx, `UPDATE ios_app_remediations SET confirmation_at=now()-interval '121 seconds'`)
	require.NoError(t, err)
	code, err := authorizeRemediationDelivery(f.ctx, cmd.CommandUUID, cmd.EnrollmentID)
	require.NoError(t, err)
	require.Equal(t, 410, code)
	require.Equal(t, "confirming", f.rem(t).State)
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, f.device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET removed_at=NULL WHERE id=$1`, f.device)
	require.NoError(t, err)
	f.remReject(t, cmd)
	require.Zero(t, f.rem(t).RejectionCount)
	require.Equal(t, "enrollment_ended", f.rem(t).Reason)
}

func TestIncidentsPostgresIOSAppRemediationConcurrency(t *testing.T) {
	f := newRemediationFixture(t)
	parallel := func(fn func() error) {
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); errs <- fn() }()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
	}
	parallel(func() error { return runRemediationPass(f.ctx) })
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediations`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediation_commands`))
	f.remConfirm(t)
	id := f.rem(t).ID
	parallel(func() error { return reconcileRemediation(f.ctx, id) })
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediation_commands WHERE kind='takeover'`))
	cmd := f.remCommand(t)
	now, clock := time.Now().UTC(), time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	report := commandReport{CommandUUID: cmd.CommandUUID.String(), Status: "Acknowledged", Identifier: remediationTestBundle, State: "ManagementRejected"}
	parallel(func() error {
		return acceptRemediationReportWithReceipt(f.ctx, cmd, report, complianceResultReceipt{&now, &clock})
	})
	require.Equal(t, 1, f.rem(t).RejectionCount)
}

func TestIncidentsPostgresIOSAppRemediationRecoveryAndTransport(t *testing.T) {
	f := newRemediationFixture(t)
	nano := newNanoComplianceFixture(t, false)
	require.NoError(t, runRemediationPass(f.ctx))
	confirm := f.remCommand(t)
	nano.queue(t, confirm)
	raw, err := plist.Marshal(map[string]any{"CommandUUID": confirm.CommandUUID.String(), "Status": "Acknowledged", "InstalledApplicationList": []any{map[string]any{"Identifier": remediationTestBundle, "Installing": false, "AppStoreVendable": true}}}, plist.XMLFormat)
	require.NoError(t, err)
	_, err = nano.writer.Exec(f.ctx, `INSERT INTO command_results(id,command_uuid,status,result) VALUES($1,$2,'Acknowledged',$3)`, confirm.EnrollmentID, confirm.CommandUUID.String(), string(raw))
	require.NoError(t, err)
	// No webhook: a restarted worker recovers canonical evidence and receipt.
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	require.Equal(t, "confirmed", f.rem(t).State)
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	takeover := f.remCommand(t)
	var calls atomic.Int32
	var transient atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if transient.Load() {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte(`{"status":{"device":{"push_error":"APNs unavailable"}}}`))
	}))
	defer server.Close()
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = server.URL
	t.Cleanup(func() { nanomdmApiUrl = oldURL })
	// A timeout, offline device or APNs failure preserves the UUID and counter.
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	require.Equal(t, takeover.CommandUUID, *f.rem(t).Command)
	require.Zero(t, f.rem(t).RejectionCount)
	transient.Store(true)
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	require.Equal(t, takeover.CommandUUID, *f.rem(t).Command)
	require.Zero(t, f.rem(t).RejectionCount)
	require.EqualValues(t, 2, calls.Load())
	// An actual HTTP timeout also preserves authority and consumes no rejection.
	oldClient := mdmHTTPClient
	mdmHTTPClient = &http.Client{Timeout: time.Nanosecond}
	t.Cleanup(func() { mdmHTTPClient = oldClient })
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	require.Equal(t, takeover.CommandUUID, *f.rem(t).Command)
	require.Zero(t, f.rem(t).RejectionCount)
	mdmHTTPClient = oldClient
	// Store a canonical terminal result, then recover it repeatedly after restart.
	nano.queue(t, takeover)
	_, err = nano.writer.Exec(f.ctx, `UPDATE commands SET request_type='InstallApplication' WHERE command_uuid=$1`, takeover.CommandUUID.String())
	require.NoError(t, err)
	raw, err = plist.Marshal(map[string]any{"CommandUUID": takeover.CommandUUID.String(), "Status": "Acknowledged", "Identifier": remediationTestBundle, "State": "ManagementRejected"}, plist.XMLFormat)
	require.NoError(t, err)
	_, err = nano.writer.Exec(f.ctx, `INSERT INTO command_results(id,command_uuid,status,result) VALUES($1,$2,'Acknowledged',$3)`, takeover.EnrollmentID, takeover.CommandUUID.String(), string(raw))
	require.NoError(t, err)
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
	require.Equal(t, 1, f.rem(t).RejectionCount)
	// Canonical reads are scoped: unmarked application commands are not exposed.
	_, err = nano.writer.Exec(f.ctx, `UPDATE commands SET command=replace(command,'<!--vidi-app-remediation-v1-->','') WHERE command_uuid=$1`, takeover.CommandUUID.String())
	require.NoError(t, err)
	exists, _, _, err := remoteComplianceResult(f.ctx, complianceDispatch{command: takeover.CommandUUID, enrollment: takeover.EnrollmentID})
	require.NoError(t, err)
	require.False(t, exists)
}

func TestIncidentsPostgresIOSAppRemediationDeliveryInvalidation(t *testing.T) {
	for _, change := range []string{"disabled", "removed", "reenrolled", "absent", "limited"} {
		t.Run(change, func(t *testing.T) {
			f := newRemediationFixture(t)
			require.NoError(t, runRemediationPass(f.ctx))
			f.remConfirm(t)
			require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
			cmd := f.remCommand(t)
			var err error
			want := 410
			switch change {
			case "disabled":
				_, err = f.pool.Exec(f.ctx, `UPDATE system_settings SET value='"disabled"' WHERE key='ios_app_remediation'`)
				want = 503
			case "removed":
				_, err = f.pool.Exec(f.ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, f.device)
			case "reenrolled":
				_, err = f.pool.Exec(f.ctx, `UPDATE devices SET ios_enrollment_generation=gen_random_uuid() WHERE id=$1`, f.device)
			case "absent":
				_, err = f.pool.Exec(f.ctx, `UPDATE ios_compliance_apps SET observation='absent',observed_at=clock_timestamp() WHERE device_id=$1`, f.device)
			case "limited":
				_, err = f.pool.Exec(f.ctx, `UPDATE ios_compliance_enrollments SET visibility='limited' WHERE device_id=$1`, f.device)
			}
			require.NoError(t, err)
			status, err := authorizeRemediationDelivery(f.ctx, cmd.CommandUUID, cmd.EnrollmentID)
			require.NoError(t, err)
			require.Equal(t, want, status)
			require.Zero(t, f.rem(t).RejectionCount)
			require.Equal(t, 0, f.count(t, `SELECT count(*) FROM ios_app_remediation_commands WHERE kind='takeover' AND delivered_at IS NOT NULL`))
		})
	}
}

func TestIncidentsPostgresIOSAppRemediationPostHandoffDisappearance(t *testing.T) {
	t.Run("new_absence_at_delivery", func(t *testing.T) {
		f := newRemediationFixture(t)
		cmd := f.remTakeover(t)
		_, err := f.pool.Exec(f.ctx, `UPDATE ios_compliance_apps SET observation='absent',observed_at=clock_timestamp() WHERE device_id=$1`, f.device)
		require.NoError(t, err)
		status, err := authorizeRemediationDelivery(f.ctx, cmd.CommandUUID, cmd.EnrollmentID)
		require.NoError(t, err)
		require.Equal(t, 410, status)
		require.Equal(t, "failed", f.rem(t).State)
		require.Equal(t, "app_disappeared_after_handoff", f.rem(t).Reason)
		require.Zero(t, f.rem(t).RejectionCount)
		require.Nil(t, f.rem(t).NextRetryAt)
		require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
		require.Nil(t, f.rem(t).Command)
	})
	f := newRemediationFixture(t)
	cmd := f.remTakeover(t)
	f.remReport(t, cmd, map[string]any{"Identifier": remediationTestBundle, "State": "ManagedButUninstalled"})
	require.Equal(t, "failed", f.rem(t).State)
	require.Equal(t, "app_disappeared_after_handoff", f.rem(t).Reason)
	require.Zero(t, f.rem(t).RejectionCount)
	require.Nil(t, f.rem(t).NextRetryAt)
	fresh := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, fresh, reportedApp{Identifier: remediationTestBundle})
	require.NoError(t, runRemediationPass(f.ctx))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediations`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediation_commands WHERE kind='takeover'`))
}

func TestIncidentsPostgresIOSAppRemediationManualRace(t *testing.T) {
	f := newRemediationFixture(t)
	require.NoError(t, runRemediationPass(f.ctx))
	id := f.rem(t).ID
	_, err := f.pool.Exec(f.ctx, `UPDATE ios_app_remediations SET state='exhausted',automatic_attempts_exhausted=true,rejection_count=3,current_command_uuid=NULL WHERE id=$1`, id)
	require.NoError(t, err)
	path := fmt.Sprintf("/devices/%s/remediations/%s/retry", f.device, id)
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- f.remRequest("POST", path, "", "teacher", f.teacher).Code }()
	}
	wg.Wait()
	close(codes)
	accepted := 0
	for code := range codes {
		if code == 202 {
			accepted++
		} else {
			require.Equal(t, 409, code)
		}
	}
	require.Equal(t, 1, accepted)
	require.Equal(t, 3, f.rem(t).RejectionCount)
	require.True(t, f.rem(t).Exhausted)
}

func TestIncidentsPostgresIOSAppRemediationPushAndBlackbox(t *testing.T) {
	f := newRemediationFixture(t)
	schema, err := os.ReadFile("../../../admin/alembic/versions/f6b7c8d9e0a1_device_blackbox.sql")
	require.NoError(t, err)
	ddl := "CREATE FUNCTION blackbox_metadata_valid" + strings.Split(strings.Split(string(schema), "CREATE FUNCTION blackbox_metadata_valid")[1], "CREATE FUNCTION record_device_blackbox_transition")[0]
	_, err = f.pool.Exec(f.ctx, ddl)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens(user_id,token) VALUES($1,'test-token')`, f.teacher)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO schedules VALUES($1,ARRAY[]::integer[],'00:00','00:01','UTC')`, f.student)
	require.NoError(t, err)
	for n := 1; n <= 3; n++ {
		cmd := f.remTakeover(t)
		f.remReject(t, cmd)
		before := f.count(t, `SELECT count(*) FROM device_blackbox_events`)
		require.NoError(t, reconcileRemediation(f.ctx, f.rem(t).ID))
		f.remReject(t, cmd)
		require.Equal(t, before, f.count(t, `SELECT count(*) FROM device_blackbox_events`))
		if n < 3 {
			_, err = f.pool.Exec(f.ctx, `UPDATE ios_app_remediations SET next_retry_at=now(),reconcile_at=now()`)
			require.NoError(t, err)
		}
	}
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM device_blackbox_events WHERE event_type='app_remediation.automatic_attempts_exhausted'`))
	require.Equal(t, 3, f.count(t, `SELECT count(*) FROM device_blackbox_events WHERE event_type='app_remediation.takeover_dispatched'`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE requires_attention AND NOT suppressed AND device_id=$1`, f.device))
	sent := 0
	send := func(_ context.Context, token, title, body string, data map[string]string, tag string) error {
		sent++
		require.Equal(t, "test-token", token)
		require.Contains(t, body, "three times")
		require.NotEmpty(t, tag)
		return nil
	}
	require.NoError(t, dispatchIncidentPushes(f.ctx, send))
	require.NoError(t, dispatchIncidentPushes(f.ctx, send))
	require.Equal(t, 1, sent)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incident_delivery_tokens`))
}

func TestIncidentsPostgresIOSAppRemediationPolicyEditCancelsTransactionally(t *testing.T) {
	f := newRemediationFixture(t)
	cmd := f.remTakeover(t)
	require.NoError(t, complianceTransaction(f.ctx, func(ctx context.Context, tx sqlExecutor) error {
		if _, err := tx.Exec(ctx, `DELETE FROM app_block_rules`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE devices SET app_block_policy_revision=app_block_policy_revision+1 WHERE id=$1`, f.device); err != nil {
			return err
		}
		return cancelUnblockedRemediations(ctx, tx, f.device)
	}))
	require.Equal(t, "canceled", f.rem(t).State)
	f.complianceRule(t, f.device, remediationTestBundle, "Example")
	f.remReport(t, cmd, map[string]any{"Identifier": remediationTestBundle, "State": "Managed"})
	fresh := f.prepareCompliance(t, f.device)
	f.reportCompliance(t, fresh, reportedApp{Identifier: remediationTestBundle})
	require.NoError(t, runRemediationPass(f.ctx))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_app_remediations`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM mdm_commands WHERE request_type='RemoveApplication'`))
}
