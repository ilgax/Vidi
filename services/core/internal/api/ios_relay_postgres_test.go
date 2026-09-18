//go:build integration

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"core/internal/relayconfig"
)

func newRelayFixture(t *testing.T) incidentFixture {
	t.Helper()
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices ADD last_dns_at timestamptz;ALTER TABLE system_settings ADD updated_at timestamptz;
 CREATE TABLE mdm_inventory(device_id uuid PRIMARY KEY,payload jsonb,captured_at timestamptz);
 CREATE TABLE mdm_profile_list_inventory(device_id uuid PRIMARY KEY,captured_at timestamptz);
 CREATE TABLE mdm_profiles(device_id uuid,identifier text,installed boolean,observed_payload_identifier text,observed_payload_uuid text,installed_at timestamptz);
 CREATE TABLE device_blackbox_events(device_id uuid,student_id uuid,service text CONSTRAINT device_blackbox_events_service_check CHECK(service IN ('core')),category text,event_type text,severity text,source_record_id text,metadata jsonb);
 CREATE TABLE enrollment_tokens(student_id uuid,pre_device_id uuid,created_at timestamptz);
 CREATE TABLE audit_events(id uuid DEFAULT gen_random_uuid(),actor_id uuid,actor_role text,action text,target_type text,target_id text);
 UPDATE devices SET platform='ios',udid=id::text;`)
	require.NoError(t, err)
	ddl, err := os.ReadFile("../../../admin/alembic/versions/f8b9c0d1e2f3_ios_relay.sql")
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, string(ddl))
	require.NoError(t, err)
	ddl, err = os.ReadFile("../../../admin/alembic/versions/f9c0d1e2f3a4_relay_identity.sql")
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, string(ddl))
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `ALTER TABLE repair_jobs ADD result text, ADD completed_at timestamptz`)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `ALTER TABLE mdm_profiles ADD desired_revision bigint NOT NULL DEFAULT 0, ADD display_name text, ADD observed_payload_version bigint, ADD last_profile_list_at timestamptz, ADD removed_at timestamptz, ADD PRIMARY KEY(device_id,identifier);
 ALTER TABLE enrollment_tokens ADD id uuid DEFAULT gen_random_uuid();
 ALTER TABLE devices ADD enrolled_at timestamptz DEFAULT now();
 ALTER TABLE audit_events ADD details jsonb,ADD created_at timestamptz;
 UPDATE devices SET ios_enrollment_generation=gen_random_uuid(),management_ready_at=now();`)
	require.NoError(t, err)
	ddl, err = os.ReadFile("../db/ios_profile_integrity.sql")
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, string(ddl))
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `CREATE FUNCTION fixture_profile_epoch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN SELECT ios_enrollment_generation INTO NEW.generation FROM devices WHERE id=NEW.device_id; RETURN NEW; END $$;
 CREATE TRIGGER fixture_profile_epoch BEFORE INSERT ON mdm_profile_list_inventory FOR EACH ROW EXECUTE FUNCTION fixture_profile_epoch();`)
	require.NoError(t, err)
	return f
}
func TestRelayPostgresReconcileRuntimeAndOwnership(t *testing.T) {
	f := newRelayFixture(t)
	var err error
	_, err = f.pool.Exec(f.ctx, `WITH inventory AS (INSERT INTO mdm_inventory VALUES($1,'{"OSVersion":"18.6"}',now())) INSERT INTO mdm_profile_list_inventory(device_id,captured_at) VALUES($1,now())`, f.device)
	require.NoError(t, err)
	s, err := loadRelayStatus(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.Equal(t, relayconfig.FleetDisabled, s.Desired.Mode)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO ios_relay_devices(device_id,runtime_override) VALUES($1,'enabled')`, f.device)
	require.NoError(t, err)
	require.NoError(t, reconcileRelayDevice(f.ctx, f.device))
	s, err = loadRelayStatus(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.Equal(t, relayconfig.Weaker, s.Desired.Mode)
	require.Equal(t, "authentication_not_configured", s.Health)
	old := s.Desired.PayloadUUID()
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM mdm_commands"))
	_, err = f.pool.Exec(f.ctx, `WITH inventory AS (UPDATE mdm_inventory SET payload='{"OSVersion":"26.0"}') INSERT INTO mdm_profiles(device_id,identifier,installed,observed_payload_identifier,observed_payload_uuid,installed_at) VALUES($1,$2,true,$2,$3,now())`, f.device, relayconfig.Identifier, old)
	require.NoError(t, err)
	require.NoError(t, reconcileRelayDevice(f.ctx, f.device))
	s, err = loadRelayStatus(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.Equal(t, relayconfig.Strict, s.Desired.Mode)
	require.Equal(t, "outdated", s.ProfileState)
	require.NotEqual(t, old, s.Desired.PayloadUUID())
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM mdm_commands"))
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_relay_devices SET runtime_override='disabled' WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	stubNanoEnqueue(t)
	var g sync.WaitGroup
	for i := 0; i < 6; i++ {
		g.Go(func() { require.NoError(t, reconcileRelayDevice(f.ctx, f.device)) })
	}
	g.Wait()
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_commands WHERE request_type='RemoveProfile'"))
	var command string
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT plist FROM mdm_commands`).Scan(&command))
	require.Contains(t, command, relayconfig.Identifier)
	for _, secret := range []string{"Bearer", "PayloadCertificateUUID", "com.apple.mdm", "com.apple.security.pkcs12"} {
		require.NotContains(t, command, secret)
	}
	router := chi.NewRouter()
	router.Get("/devices/{id}/relay", HandleGetRelay)
	router.Get("/devices/{id}/network-activity", HandleRelayActivity)
	for _, handler := range []string{"relay", "network-activity"} {
		for _, tc := range []struct {
			id   uuid.UUID
			want int
		}{{f.teacher, 200}, {f.other, 403}} {
			request := httptest.NewRequest(http.MethodGet, "/devices/"+f.device.String()+"/"+handler, strings.NewReader("")).WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: tc.id, Role: "teacher"}))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			require.Equal(t, tc.want, response.Code, response.Body.String())
		}
	}
}

func TestRelayPostgresRuntimeAPIs(t *testing.T) {
	f := newRelayFixture(t)
	stubNanoEnqueue(t)
	router := chi.NewRouter()
	router.Put("/devices/{id}/relay", HandleSetRelay)
	router.Put("/relay/config", HandleRelayConfig)
	router.Get("/relay/config", HandleRelayConfig)
	request := func(method, path, body, role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: f.dev, Role: role}))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 403, request("PUT", "/relay/config", `{"fleet_enabled":true}`, "teacher").Code)
	require.Equal(t, 400, request("PUT", "/relay/config", `{"fleet_enabled":true,"additional_excluded_domains":["apple.com"]}`, "dev").Code)
	require.Equal(t, 400, request("PUT", "/relay/config", `{"fleet_enabled":true,"profile":"arbitrary"}`, "dev").Code)
	response := request("PUT", "/relay/config", `{"fleet_enabled":false,"additional_excluded_domains":[" Login.Apple.Com. ","login.apple.com"]}`, "dev")
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"additional_excluded_domains":["login.apple.com"]`)
	// Both mandatory Vidi roots are stripped from the editable projection and
	// the persisted desired endpoint is the canonical Vidi hostname.
	response = request("PUT", "/relay/config", `{"fleet_enabled":false,"additional_excluded_domains":["umitylmz.com","vidi.ilgax.dev","login.apple.com"]}`, "dev")
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"additional_excluded_domains":["login.apple.com"]`)
	require.NotContains(t, response.Body.String(), `"additional_excluded_domains":["umitylmz.com"`)
	require.NotContains(t, response.Body.String(), `"vidi.ilgax.dev"`)
	require.Contains(t, response.Body.String(), "relay.vidi.ilgax.dev")
	response = request("PUT", "/devices/"+f.device.String()+"/relay", `{"override":"enabled"}`, "dev")
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"override":"enabled"`)
	require.Contains(t, response.Body.String(), `"authentication":"not_configured"`)
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM mdm_commands WHERE request_type='InstallProfile'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_commands WHERE request_type='ProfileList'"))
}
