//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"core/internal/relayconfig"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func profileInventoryCommand(t *testing.T, f incidentFixture) mdmCommandRow {
	t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.ctx, `INSERT INTO mdm_commands(id,device_id,command_uuid,request_type,purpose,state,enrollment_id,created_at) VALUES($1,$2,$1,'ProfileList',$3,'pending',$4,clock_timestamp())`, id, f.device, CommandPurposeProfileList, f.device.String())
	require.NoError(t, err)
	return mdmCommandRow{CommandUUID: id, DeviceID: f.device, EnrollmentID: f.device.String(), RequestType: "ProfileList", Purpose: CommandPurposeProfileList}
}
func profileInventoryReport(t *testing.T, f incidentFixture) commandReport {
	t.Helper()
	xml := generateProfileXMLWithDNS(f.device, "", nil, "en", legacyIOSDNSConfig())
	var p reportedProfile
	require.NoError(t, plistUnmarshal([]byte(xml), &p))
	return commandReport{Status: "Acknowledged", ProfileListPresent: true, ProfileList: []reportedProfile{p}}
}
func TestProfileIntegrityPostgresReceiptEpochReplayAndStale(t *testing.T) {
	f := newRelayFixture(t)
	_, err := f.pool.Exec(f.ctx, `INSERT INTO mdm_inventory VALUES($1,'{"OSVersion":"26.0"}',now());`, f.device)
	require.NoError(t, err)
	command := profileInventoryCommand(t, f)
	report := profileInventoryReport(t, f)
	require.NoError(t, acceptProfileInventory(f.ctx, command, report))
	var first time.Time
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT captured_at FROM mdm_profile_list_inventory WHERE device_id=$1`, f.device).Scan(&first))
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() { require.NoError(t, acceptProfileInventory(f.ctx, command, report)) })
	}
	group.Wait()
	var last time.Time
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT captured_at FROM mdm_profile_list_inventory WHERE device_id=$1`, f.device).Scan(&last))
	require.Equal(t, first, last)
	summary, err := loadIntegritySummary(f.ctx, f.device, bootstrapRegistryIdentifier, "bootstrap", "Bootstrap")
	require.NoError(t, err)
	require.Equal(t, "current", summary.State)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM ios_bootstrap_profile_expectations`))
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_profile_integrity SET observed_at=now()-interval '1 hour' WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	summary, err = loadIntegritySummary(f.ctx, f.device, bootstrapRegistryIdentifier, "bootstrap", "Bootstrap")
	require.NoError(t, err)
	require.Equal(t, "unknown", summary.State)
	old := profileInventoryCommand(t, f)
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET ios_enrollment_generation=gen_random_uuid() WHERE id=$1`, f.device)
	require.NoError(t, err)
	require.NoError(t, acceptProfileInventory(f.ctx, old, commandReport{Status: "Acknowledged", ProfileListPresent: true}))
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT captured_at FROM mdm_profile_list_inventory WHERE device_id=$1`, f.device).Scan(&last))
	require.Equal(t, first, last)
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE type='ios_bootstrap_profile_changed'`))
}
func TestProfileIntegrityPostgresAlertsAndRecovery(t *testing.T) {
	f := newRelayFixture(t)
	var generation uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT ios_enrollment_generation FROM devices WHERE id=$1`, f.device).Scan(&generation))
	at := time.Now().UTC().Add(-2 * time.Hour)
	record := func(state string, when time.Time) {
		require.NoError(t, incidentTransaction(f.ctx, func(ctx context.Context, _ sqlExecutor) error {
			return recordProfileIntegrity(ctx, f.device, generation, &f.student, relayconfig.Identifier, "managed", state, when, nil)
		}))
	}
	record("missing", at)
	var severity string
	var attention bool
	check := func(want string, att bool) {
		require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT teacher_severity,requires_attention FROM incidents WHERE type=$1 ORDER BY first_seen_at DESC LIMIT 1`, managedProfileIncident).Scan(&severity, &attention))
		require.Equal(t, want, severity)
		require.Equal(t, att, attention)
	}
	check("info", false)
	// Offline/stale reevaluation is not a receipt and cannot escalate.
	_, err := ObserveIncident(f.ctx, IncidentObservation{Type: managedProfileIncident, Key: f.device.String() + ":" + generation.String() + ":" + relayconfig.Identifier, DeviceID: &f.device, StudentID: &f.student, At: at.Add(time.Hour), Reevaluate: true})
	require.NoError(t, err)
	check("info", false)
	record("missing", at.Add(10*time.Minute))
	check("warning", false)
	record("missing", at.Add(time.Hour))
	check("warning", true)
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incident_deliveries WHERE audience='teacher'`))
	record("unknown", at.Add(65*time.Minute))
	check("warning", true)
	record("current", at.Add(70*time.Minute))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE type='ios_managed_profile_drift' AND state='resolved'`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM device_blackbox_events WHERE event_type='profile_integrity.drift_detected'`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM device_blackbox_events WHERE event_type='profile_integrity.recovered'`))
	for range 2 {
		require.NoError(t, incidentTransaction(f.ctx, func(ctx context.Context, _ sqlExecutor) error {
			return recordProfileIntegrity(ctx, f.device, generation, &f.student, bootstrapRegistryIdentifier, "bootstrap", "drifted", time.Now(), nil)
		}))
	}
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incident_deliveries WHERE audience='teacher'`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE type='ios_bootstrap_profile_changed' AND teacher_severity='warning' AND requires_attention`))
}
func TestProfileIntegrityPostgresRuntimeAndAuthorization(t *testing.T) {
	f := newRelayFixture(t)
	for _, tc := range []struct {
		global, override string
		want             bool
	}{{"disabled", "inherit", false}, {"enabled", "inherit", true}, {"disabled", "enabled", true}, {"enabled", "disabled", false}} {
		raw, _ := json.Marshal(tc.global)
		_, err := f.pool.Exec(f.ctx, `INSERT INTO system_settings(key,value) VALUES('ios_profile_repair',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw)
		require.NoError(t, err)
		_, err = f.pool.Exec(f.ctx, `INSERT INTO ios_profile_repair_devices VALUES($1,$2) ON CONFLICT(device_id) DO UPDATE SET runtime_override=EXCLUDED.runtime_override`, f.device, tc.override)
		require.NoError(t, err)
		enabled, err := profileRepairRuntime(f.ctx, f.pool, f.device)
		require.NoError(t, err)
		require.Equal(t, tc.want, enabled)
	}
	router := chi.NewRouter()
	router.Put("/setting", HandleIOSProfileRepairSetting)
	router.Post("/devices/{id}/repair", HandleIOSProfileRepair)
	for _, actor := range []teacherCtx{{ID: f.teacher, Role: "teacher"}, {ID: f.dev, ActorID: f.dev, Role: "dev", ActorRole: "dev"}} {
		r := httptest.NewRequest(http.MethodPut, "/setting", strings.NewReader(`{"value":"enabled"}`)).WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, actor))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if actor.Role == "teacher" {
			require.Equal(t, 403, w.Code)
		} else {
			require.Equal(t, 200, w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/devices/"+f.device.String()+"/repair", nil).WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: f.other, Role: "teacher"}))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, 403, w.Code)
}

func TestProfileIntegrityPostgresSchedulerAndRemoval(t *testing.T) {
	f := newRelayFixture(t)
	stubNanoEnqueue(t)
	_, err := f.pool.Exec(f.ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, f.otherDevice)
	require.NoError(t, err)

	// Existing NotNow suppresses both scheduler replicas, including after restarts.
	c := profileInventoryCommand(t, f)
	_, err = f.pool.Exec(f.ctx, `UPDATE mdm_commands SET state='not_now' WHERE command_uuid=$1`, c.CommandUUID)
	require.NoError(t, err)
	require.NoError(t, refreshProfileIntegrity(f.ctx))
	require.NoError(t, refreshProfileIntegrity(f.ctx))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM mdm_commands WHERE request_type='ProfileList'`))
	_, err = f.pool.Exec(f.ctx, `UPDATE mdm_commands SET state='failed' WHERE command_uuid=$1`, c.CommandUUID)
	require.NoError(t, err)
	require.NoError(t, refreshProfileIntegrity(f.ctx))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM mdm_commands WHERE request_type='ProfileList'`))
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, f.device)
	require.NoError(t, err)
	c = profileInventoryCommand(t, f)
	require.NoError(t, acceptProfileInventory(f.ctx, c, commandReport{Status: "Acknowledged", ProfileListPresent: true}))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM ios_profile_integrity`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incident_deliveries`))
}

func TestProfileIntegrityPostgresNewGenerationExpectation(t *testing.T) {
	f := newRelayFixture(t)
	id := uuid.New()
	m, err := historicalBootstrapManifest(id)
	require.NoError(t, err)
	m.Signer = "proven-at-download"
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO enrollment_tokens(pre_device_id,created_at,ios_bootstrap_manifest) VALUES($1,now(),$2)`, id, raw)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO devices(id,student_id,platform,udid) VALUES($1,$2,'ios',$3)`, id, f.student, id.String())
	require.NoError(t, err)
	var stored []byte
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT e.manifest FROM ios_bootstrap_profile_expectations e JOIN devices d ON d.id=e.device_id AND d.ios_enrollment_generation=e.enrollment_generation WHERE d.id=$1`, id).Scan(&stored))
	var got profileManifest
	require.NoError(t, json.Unmarshal(stored, &got))
	require.Equal(t, m, got)
}

// Relay desired-state reconciliation owns its lifecycle and never waits for the
// Profile Repair rollout. NanoMDM delivery authorization only checks the pending
// sealed command against the current Relay desired state.
func TestProfileIntegrityPostgresRelayConvergesWithoutRepairRollout(t *testing.T) {
	f := newRelayFixture(t)
	configureRelayIdentity(t)
	_, err := f.pool.Exec(f.ctx, `INSERT INTO mdm_inventory VALUES($1,'{"OSVersion":"26.0"}',now())`, f.device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO ios_relay_devices(device_id,runtime_override) VALUES($1,'enabled')`, f.device)
	require.NoError(t, err)

	// Profile Repair rollout is disabled for both global and device.
	enabled, err := profileRepairRuntime(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.False(t, enabled)
	allowed, err := profileRepairAllowed(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.False(t, allowed)

	// A fresh ProfileList that omits the managed Relay profile still converges
	// automatically: enabled + missing -> InstallProfile.
	c := profileInventoryCommand(t, f)
	r := profileInventoryReport(t, f)
	require.NoError(t, acceptProfileInventory(f.ctx, c, r))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM mdm_commands WHERE request_type='InstallProfile'`))

	// Manual "Repair now" remains gated by its own rollout.
	require.Error(t, requireProfileRepair(f.ctx, f.device))

	// NanoMDM handoff authorization does not depend on the Profile Repair
	// rollout either: the pending command matches the current desired state.
	var repair uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT command_uuid FROM mdm_commands WHERE request_type='InstallProfile'`).Scan(&repair))
	status, err := authorizeProfileRepairDelivery(f.ctx, repair, f.device.String())
	require.NoError(t, err)
	require.Equal(t, 204, status)

	// Changing the effective Relay runtime changes the desired hash. The stale
	// pending install is fenced immediately before handoff.
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_relay_devices SET runtime_override='disabled' WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	status, err = authorizeProfileRepairDelivery(f.ctx, repair, f.device.String())
	require.NoError(t, err)
	require.Equal(t, 410, status)

	// Re-enabling the device override matches the original sealed install again;
	// it was never replaced, so the same command can still be delivered.
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_relay_devices SET runtime_override='enabled' WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	status, err = authorizeProfileRepairDelivery(f.ctx, repair, f.device.String())
	require.NoError(t, err)
	require.Equal(t, 204, status)

	// ACK is delivery only. The old observation must not become healthy.
	require.NoError(t, updateCommandState(f.ctx, repair, CommandStateAcked, ""))
	summary, err := loadIntegritySummary(f.ctx, f.device, relayconfig.Identifier, "managed", "Relay")
	require.NoError(t, err)
	require.Equal(t, "pending_repair", summary.State)
	s, err := loadRelayStatus(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	c = profileInventoryCommand(t, f)
	r.ProfileList = append(r.ProfileList, reportedProfile{Identifier: relayconfig.Identifier, UUID: s.Desired.PayloadUUID()})
	require.NoError(t, acceptProfileInventory(f.ctx, c, r))
	summary, err = loadIntegritySummary(f.ctx, f.device, relayconfig.Identifier, "managed", "Relay")
	require.NoError(t, err)
	require.Equal(t, "current", summary.State)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM device_blackbox_events WHERE event_type='profile_integrity.repair_verified'`))
}
