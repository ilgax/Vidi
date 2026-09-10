//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"core/internal/db"
	"core/internal/security"
)

func newAccessFixture(t *testing.T) incidentFixture {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `CREATE TABLE audit_events(actor_id text,actor_role text,action text,target_type text,target_id text,created_at timestamptz);
 CREATE TABLE app_block_rules(id uuid PRIMARY KEY,package_name text,rule_type text,mode text,config jsonb,app_label text,created_by uuid,student_id uuid,device_id uuid,platform text);
 ALTER TABLE devices ADD push_token text;`)
	require.NoError(t, err)
	for range 2 {
		_, err = f.pool.Exec(f.ctx, db.AppAccessSchema)
		require.NoError(t, err)
	}
	_, err = f.pool.Exec(f.ctx, `INSERT INTO app_block_rules(id,package_name,rule_type,mode,config,app_label,created_by,platform)
 VALUES($1,'com.video.app','always_block','configured','{}','Video',$2,'android')`, uuid.New(), f.teacher)
	require.NoError(t, err)
	return f
}
func accessInput() appAccessInput {
	return appAccessInput{PackageName: "com.video.app", Reason: "schoolwork", Message: "Biology tutorial", Duration: "30m"}
}
func accessStateFor(t *testing.T, f incidentFixture, device uuid.UUID, pkg string) map[string]any {
	r := httptest.NewRequest("GET", "/api/mdm/app-access?package="+pkg, nil).WithContext(f.ctx)
	r.Header.Set("X-Device-ID", security.GenerateDeviceToken(device.String(), jwtSecret()))
	w := httptest.NewRecorder()
	HandleDeviceAccessState(w, r)
	require.Equal(t, 200, w.Code, w.Body.String())
	var state map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &state))
	return state["data"].(map[string]any)
}
func TestAppAccessPostgresLifecycle(t *testing.T) {
	f := newAccessFixture(t)
	_, err := f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens(user_id,token) VALUES($1,'owner'),($2,'unrelated'),($3,'developer')`, f.teacher, f.other, f.dev)
	require.NoError(t, err)
	id, created, err := createAccess(f.ctx, f.device, accessInput())
	require.NoError(t, err)
	require.True(t, created)
	duplicate, created, err := createAccess(f.ctx, f.device, accessInput())
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, id, duplicate)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM app_access_requests`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE type='app_access_request' AND requires_attention AND resolved_at IS NULL`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incident_deliveries`))
	calls := 0
	sender := func(ctx context.Context, token, title, body string, data map[string]string, tag string) error {
		calls++
		require.Equal(t, "owner", token)
		require.Equal(t, "App access requested", title)
		require.Contains(t, body, "Video")
		require.Contains(t, body, "Biology tutorial")
		require.Contains(t, data["url"], id.String())
		return nil
	}
	require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
	require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
	require.Equal(t, 1, calls)
	require.False(t, accessStateFor(t, f, f.device, "com.video.app")["allowed"].(bool))
	require.Error(t, resolveAccess(f.ctx, teacherCtx{ID: f.other, Role: "teacher"}, id, "approve", "30m"))
	teacher := teacherCtx{ID: f.teacher, Role: "teacher"}
	require.NoError(t, resolveAccess(f.ctx, teacher, id, "approve", "30m"))
	require.NoError(t, resolveAccess(f.ctx, teacher, id, "deny", ""))
	require.NoError(t, resolveAccess(f.ctx, teacher, id, "approve", "1h"))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM app_access_grants`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE type='app_access_request' AND resolved_at IS NULL`))
	state := accessStateFor(t, f, f.device, "com.video.app")
	require.Equal(t, true, state["allowed"])
	activeID, created, err := createAccess(f.ctx, f.device, accessInput())
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, id, activeID)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM app_access_requests`))
	require.Equal(t, false, accessStateFor(t, f, f.device, "com.other.app")["allowed"])
	// Another device of the SAME student still cannot use this grant.
	device2 := uuid.New()
	_, err = f.pool.Exec(f.ctx, `INSERT INTO devices(id,student_id,name) VALUES($1,$2,'Second tablet')`, device2, f.student)
	require.NoError(t, err)
	require.Equal(t, false, accessStateFor(t, f, device2, "com.video.app")["allowed"])
	decisions, err := deviceAccessDecisions(f.ctx, f.device)
	require.NoError(t, err)
	require.Len(t, decisions, 1)
	require.Equal(t, "approved", decisions[0]["status"])
	require.NotContains(t, decisions[0], "resolved_by")
	require.NoError(t, resolveAccess(f.ctx, teacher, id, "revoke", ""))
	require.NoError(t, resolveAccess(f.ctx, teacher, id, "revoke", ""))
	require.Equal(t, false, accessStateFor(t, f, f.device, "com.video.app")["allowed"])
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM audit_events WHERE action='app_access.revoked'`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM app_block_rules WHERE mode='configured'`))
}

func TestAppAccessPostgresTeacherReadScopeAndPolicyCancellation(t *testing.T) {
	f := newAccessFixture(t)
	id, _, err := createAccess(f.ctx, f.device, accessInput())
	require.NoError(t, err)
	for _, actor := range []uuid.UUID{f.teacher, f.other, f.dev} {
		r := httptest.NewRequest("GET", "/api/teacher/access-requests?request="+id.String(), nil)
		r = r.WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: actor, Role: "teacher"}))
		w := httptest.NewRecorder()
		HandleTeacherListAccess(w, r)
		require.Equal(t, 200, w.Code, w.Body.String())
		var response struct {
			Data []map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		if actor == f.teacher {
			require.Len(t, response.Data, 1)
			require.Equal(t, id.String(), response.Data[0]["id"])
		} else {
			require.Empty(t, response.Data)
		}
	}
	_, err = f.pool.Exec(f.ctx, `UPDATE app_block_rules SET config='{"allow_access_requests":false}'`)
	require.NoError(t, err)
	require.NoError(t, resolveAccess(f.ctx, teacherCtx{ID: f.teacher, Role: "teacher"}, id, "approve", "30m"))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM app_access_requests WHERE status='cancelled'`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM app_access_grants`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE resolved_at IS NULL`))
	r := httptest.NewRequest("GET", "/api/mdm/app-access?package=com.video.app", nil).WithContext(f.ctx)
	r.Header.Set("X-Device-ID", f.device.String())
	w := httptest.NewRecorder()
	HandleDeviceAccessState(w, r)
	require.Equal(t, 401, w.Code)
}

func TestAppAccessPostgresConcurrency(t *testing.T) {
	f := newAccessFixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	ids := make(chan uuid.UUID, 20)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, _, err := createAccess(f.ctx, f.device, accessInput())
			errs <- err
			ids <- id
		}()
	}
	wg.Wait()
	close(errs)
	close(ids)
	for err := range errs {
		require.NoError(t, err)
	}
	var id uuid.UUID
	for value := range ids {
		if id == uuid.Nil {
			id = value
		}
		require.Equal(t, id, value)
	}
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incident_deliveries`))
	errs = make(chan error, 20)
	for n := range 12 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			action := "approve"
			if n%2 == 0 {
				action = "deny"
			}
			errs <- resolveAccess(f.ctx, teacherCtx{ID: f.teacher, Role: "teacher"}, id, action, "10m")
		}(n)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM audit_events WHERE action IN ('app_access.approved','app_access.denied')`))
	require.LessOrEqual(t, f.count(t, `SELECT count(*) FROM app_access_grants`), 1)
}

func TestAppAccessPostgresDenialExpiryAndHardPolicies(t *testing.T) {
	for _, scenario := range []string{"denial", "request_expiry", "grant_expiry", "policy_veto", "dev_policy", "ownership_change"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAccessFixture(t)
			id, _, err := createAccess(f.ctx, f.device, accessInput())
			require.NoError(t, err)
			teacher := teacherCtx{ID: f.teacher, Role: "teacher"}
			if scenario == "denial" {
				require.NoError(t, resolveAccess(f.ctx, teacher, id, "deny", ""))
				decisions, err := deviceAccessDecisions(f.ctx, f.device)
				require.NoError(t, err)
				require.Equal(t, "denied", decisions[0]["status"])
				_, _, err = createAccess(f.ctx, f.device, accessInput())
				require.ErrorIs(t, err, errAccessCooldown)
				return
			}
			if scenario == "request_expiry" {
				_, err = f.pool.Exec(f.ctx, `UPDATE app_access_requests SET created_at=now()-interval '1 hour',expires_at=now()-interval '1 second' WHERE id=$1`, id)
				require.NoError(t, err)
				require.NoError(t, resolveAccess(f.ctx, teacher, id, "approve", "30m"))
				require.Equal(t, 0, f.count(t, `SELECT count(*) FROM app_access_grants`))
				require.Equal(t, 1, f.count(t, `SELECT count(*) FROM app_access_requests WHERE status='expired'`))
				return
			}
			require.NoError(t, resolveAccess(f.ctx, teacher, id, "approve", "10m"))
			switch scenario {
			case "grant_expiry":
				_, err = f.pool.Exec(f.ctx, `UPDATE app_access_grants SET granted_at=now()-interval '1 hour',expires_at=now()-interval '1 second'`)
			case "policy_veto":
				_, err = f.pool.Exec(f.ctx, `UPDATE app_block_rules SET config='{"allow_access_requests":false}'`)
			case "dev_policy":
				_, err = f.pool.Exec(f.ctx, `UPDATE users SET role='dev' WHERE id=$1`, f.teacher)
			case "ownership_change":
				_, err = f.pool.Exec(f.ctx, `UPDATE users SET created_by=$1 WHERE id=$2`, f.other, f.student)
			}
			require.NoError(t, err)
			require.Equal(t, false, accessStateFor(t, f, f.device, "com.video.app")["allowed"])
			if scenario == "grant_expiry" {
				require.NoError(t, ExpireAppAccess(f.ctx))
				require.Equal(t, 1, f.count(t, `SELECT count(*) FROM audit_events WHERE action='app_access.grant_expired'`))
			}
		})
	}
}

func TestAppAccessPostgresAtomicRollbackAndOffline(t *testing.T) {
	f := newAccessFixture(t)
	_, err := f.pool.Exec(f.ctx, `DROP TABLE audit_events`)
	require.NoError(t, err)
	_, _, err = createAccess(f.ctx, f.device, accessInput())
	require.Error(t, err)
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM app_access_requests`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incident_deliveries`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents`))
	ctx, cancel := context.WithTimeout(f.ctx, time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	r := httptest.NewRequest("GET", "/api/mdm/app-access?package=com.video.app", nil).WithContext(ctx)
	r.Header.Set("X-Device-ID", security.GenerateDeviceToken(f.device.String(), jwtSecret()))
	w := httptest.NewRecorder()
	HandleDeviceAccessState(w, r)
	require.Equal(t, 503, w.Code)
}
