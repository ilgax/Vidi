//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"core/internal/db"
	"core/internal/security"
	"core/relaysecure"
)

// Invoked only by the production Alembic-chain fixture in Admin. Never uses
// application DATABASE_URL or constructs replacement domain tables.
// ensureTestSecret gives fixtures that sign with jwtSecret() a non-empty key;
// Core never validates signatures made with an empty secret. A secret supplied
// by an outer harness (for example the Admin migration suite) is kept.
func ensureTestSecret(t *testing.T) {
	t.Helper()
	if os.Getenv("SECRET_KEY") == "" {
		t.Setenv("SECRET_KEY", "core-fixture-secret-not-production")
	}
}

func TestDeviceOperationsMigratedSchemaProbe(t *testing.T) {
	dsn := os.Getenv("VIDI_DEVICE_OPERATIONS_PROBE")
	if dsn == "" {
		t.Skip("production-chain probe not configured")
	}
	ensureTestSecret(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	original := db.Pool
	db.Pool = &db.ScopedPool{Pool: pool}
	t.Cleanup(func() { db.Pool = original })
	require.NoError(t, db.MigrateSchema(ctx))
	require.NoError(t, db.MigrateSchema(ctx))
	_, err = pool.Exec(ctx, `INSERT INTO system_settings(key,value) VALUES('maintenance_mode','false') ON CONFLICT(key) DO NOTHING`)
	require.NoError(t, err)
	teacher, student, device := uuid.New(), uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users(id,password_hash,role) VALUES($1,'fixture','teacher');`, teacher)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO users(id,password_hash,role,created_by) VALUES($1,'fixture','student',$2)`, student, teacher)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,protection_health) VALUES($1,$2,$3,'android','{"vpn_recovery":{"capability_version":2}}')`, device, student, "fixture-"+device.String())
	require.NoError(t, err)
	call := func(method, path, key string, actor uuid.UUID) *httptest.ResponseRecorder {
		router := chi.NewRouter()
		router.Post("/devices/{id}/vpn-recovery", HandleTeacherCreateVPNRecovery)
		router.Post("/overview/usage-refresh", HandleTeacherRefreshOverviewUsage)
		router.Post("/devices/{id}/dns-retry", HandleTeacherCreateDNSRetry)
		router.Post("/devices/{id}/screen-time/requests", HandleTeacherCreateScreenTimeRequest)
		router.Post("/devices/{id}/ios/apps/refresh", HandleTeacherRefreshIOSApps)
		router.Post("/devices/{id}/ios/refresh", HandleTeacherRefreshIOSStatus)
		router.Post("/devices/{id}/ios/profile-repair", HandleIOSProfileRepair)
		router.Post("/devices/{id}/ios/reconcile", HandleTeacherReconcileIOSProfiles)
		router.Post("/devices/{id}/lock", HandleTeacherLockDevice)
		router.Post("/devices/{id}/unlock", HandleTeacherUnlockDevice)
		router.Get("/devices/{id}/operations", HandleTeacherDeviceOperations)
		router.Get("/operations/lookup", HandleTeacherOperationLookup)
		router.Get("/operations/{operation_id}", HandleTeacherGetOperation)
		request := httptest.NewRequest(method, path, nil)
		request = request.WithContext(context.WithValue(request.Context(), ctxTeacherKey{}, teacherCtx{ID: actor, Role: "teacher", ActorID: actor, ActorRole: "teacher"}))
		if key != "" {
			request.Header.Set("Idempotency-Key", key)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	key := uuid.NewString()
	first := call("POST", "/devices/"+device.String()+"/vpn-recovery", key, teacher)
	require.Equal(t, 202, first.Code, first.Body.String())
	var accepted struct {
		Meta struct {
			Operation struct {
				ID string `json:"operation_id"`
			} `json:"operation"`
		} `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &accepted))
	require.Regexp(t, publicOperationID, accepted.Meta.Operation.ID)
	repeated := call("POST", "/devices/"+device.String()+"/vpn-recovery", key, teacher)
	require.Equal(t, 202, repeated.Code, repeated.Body.String())
	require.Contains(t, repeated.Body.String(), accepted.Meta.Operation.ID)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM vpn_recovery_requests WHERE device_id=$1`, device).Scan(&count))
	require.Equal(t, 1, count)
	page := call("GET", "/devices/"+device.String()+"/operations", "", teacher)
	require.Equal(t, 200, page.Code, page.Body.String())
	require.Contains(t, page.Body.String(), "waiting_for_device")
	lookup := call("GET", "/operations/lookup?client_request_id="+key, "", teacher)
	require.Equal(t, 200, lookup.Code, lookup.Body.String())
	require.Contains(t, lookup.Body.String(), `"confirmed":true`)
	require.Equal(t, 404, call("GET", "/operations/"+accepted.Meta.Operation.ID, "", uuid.New()).Code)
	_, err = pool.Exec(ctx, `UPDATE vpn_recovery_requests SET status='succeeded',received_at=now(),completed_at=now() WHERE device_id=$1`, device)
	require.NoError(t, err)
	result := call("GET", "/operations/"+accepted.Meta.Operation.ID, "", teacher)
	require.Equal(t, 200, result.Code, result.Body.String())
	require.Contains(t, result.Body.String(), `"state":"verified"`)
	var version int64
	require.NoError(t, pool.QueryRow(ctx, `SELECT version FROM device_operations WHERE operation_id=$1`, accepted.Meta.Operation.ID).Scan(&version))
	require.Equal(t, int64(2), version)
	_, err = pool.Exec(ctx, `UPDATE vpn_recovery_requests SET status=status WHERE device_id=$1`, device)
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx, `SELECT version FROM device_operations WHERE operation_id=$1`, accepted.Meta.Operation.ID).Scan(&version))
	require.Equal(t, int64(2), version)
	// Source retention deletes identity and receipt; no permanent copy of history.
	_, err = pool.Exec(ctx, `DELETE FROM vpn_recovery_requests WHERE device_id=$1`, device)
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM device_operation_receipts WHERE client_request_id=$1`, key).Scan(&count))
	require.Zero(t, count)

	operationIDFrom := func(t *testing.T, response *httptest.ResponseRecorder) string {
		t.Helper()
		require.True(t, response.Code >= 200 && response.Code < 300, response.Body.String())
		var envelope struct {
			Meta struct {
				Operation struct {
					ID string `json:"operation_id"`
				} `json:"operation"`
			} `json:"meta"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
		require.Regexp(t, publicOperationID, envelope.Meta.Operation.ID)
		return envelope.Meta.Operation.ID
	}
	t.Run("concurrent source acceptance and actor-scoped lookup", func(t *testing.T) {
		same := uuid.NewString()
		var group sync.WaitGroup
		results := make(chan *httptest.ResponseRecorder, 2)
		for range 2 {
			group.Add(1)
			go func() {
				defer group.Done()
				results <- call("POST", "/devices/"+device.String()+"/screen-time/requests", same, teacher)
			}()
		}
		group.Wait()
		close(results)
		ids := map[string]bool{}
		for response := range results {
			ids[operationIDFrom(t, response)] = true
		}
		require.Len(t, ids, 1)
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM screen_time_requests WHERE device_id=$1`, device).Scan(&count))
		require.Equal(t, 1, count)
		foreign := call("GET", "/operations/lookup?client_request_id="+same, "", uuid.New())
		require.Equal(t, 200, foreign.Code)
		require.Contains(t, foreign.Body.String(), `"confirmed":false`)
		conflict := call("POST", "/devices/"+device.String()+"/vpn-recovery", same, teacher)
		require.Equal(t, 409, conflict.Code)
		// A second key retains the family's natural pending-work deduplication.
		other := operationIDFrom(t, call("POST", "/devices/"+device.String()+"/screen-time/requests", uuid.NewString(), teacher))
		require.True(t, ids[other])
	})
	t.Run("persistent lock supersession and idempotent replay", func(t *testing.T) {
		key := uuid.NewString()
		id := operationIDFrom(t, call("POST", "/devices/"+device.String()+"/lock", key, teacher))
		result := call("GET", "/operations/"+id, "", teacher)
		require.Contains(t, result.Body.String(), `"expires_at":null`)
		var revision int64
		require.NoError(t, pool.QueryRow(ctx, `SELECT lock_revision FROM devices WHERE id=$1`, device).Scan(&revision))
		require.Equal(t, id, operationIDFrom(t, call("POST", "/devices/"+device.String()+"/lock", key, teacher)))
		var after int64
		require.NoError(t, pool.QueryRow(ctx, `SELECT lock_revision FROM devices WHERE id=$1`, device).Scan(&after))
		require.Equal(t, revision, after)
		unlock := operationIDFrom(t, call("POST", "/devices/"+device.String()+"/unlock", uuid.NewString(), teacher))
		result = call("GET", "/operations/"+id, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"superseded"`)
		require.Equal(t, id, operationIDFrom(t, call("POST", "/devices/"+device.String()+"/lock", key, teacher)))
		var locked bool
		require.NoError(t, pool.QueryRow(ctx, `SELECT locked_until IS NOT NULL FROM devices WHERE id=$1`, device).Scan(&locked))
		require.False(t, locked)
		require.Contains(t, call("GET", "/operations/"+unlock, "", teacher).Body.String(), `"state":"waiting_for_device"`)
	})
	t.Run("full inventory receipt and empty result", func(t *testing.T) {
		ios := uuid.New()
		generation := uuid.New()
		enrollment := "fixture-ios-" + ios.String()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,ios_enrollment_generation) VALUES($1,$2,$3,'ios',$4)`, ios, student, enrollment, generation)
		require.NoError(t, err)
		key := uuid.NewString()
		id := operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/apps/refresh", key, teacher))
		require.Equal(t, id, operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/apps/refresh", key, teacher)))
		var command uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT mdm_command_id FROM device_operations WHERE operation_id=$1`, id).Scan(&command))
		cmd := mdmCommandRow{CommandUUID: command, DeviceID: ios, EnrollmentID: enrollment, RequestType: "InstalledApplicationList", Purpose: CommandPurposeInstalledAppList}
		// Filtered scans cannot commit a full-inventory receipt.
		filtered := cmd
		filtered.Purpose = "ios:AppCompliance"
		require.Error(t, acceptOperationInventory(ctx, filtered, commandReport{InstalledApps: []reportedApp{}, InstalledAppsPresent: true}))
		report := commandReport{InstalledApps: []reportedApp{}, InstalledAppsPresent: true}
		require.NoError(t, acceptOperationInventory(ctx, cmd, report))
		result := call("GET", "/operations/"+id, "", teacher)
		require.Equal(t, 200, result.Code, result.Body.String())
		require.Contains(t, result.Body.String(), `"state":"verified"`)
		require.Contains(t, result.Body.String(), `"revision":"inv_`)
		require.NotContains(t, result.Body.String(), command.String())
		require.NotContains(t, result.Body.String(), enrollment)
		require.NoError(t, pool.QueryRow(ctx, `SELECT version FROM device_operations WHERE operation_id=$1`, id).Scan(&version))
		before := version
		require.NoError(t, acceptOperationInventory(ctx, cmd, report))
		require.NoError(t, pool.QueryRow(ctx, `SELECT version FROM device_operations WHERE operation_id=$1`, id).Scan(&version))
		require.Equal(t, before, version)
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM mdm_installed_apps WHERE device_id=$1`, ios).Scan(&count))
		require.Zero(t, count)
		// A new full scan is allowed after completion, without a new cooldown.
		next := operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/apps/refresh", uuid.NewString(), teacher))
		require.NotEqual(t, id, next)
		require.NoError(t, pool.QueryRow(ctx, `SELECT mdm_command_id FROM device_operations WHERE operation_id=$1`, next).Scan(&cmd.CommandUUID))
		_, err = pool.Exec(ctx, `UPDATE devices SET ios_enrollment_generation=gen_random_uuid(),enrolled_at=now() WHERE id=$1`, ios)
		require.NoError(t, err)
		require.NoError(t, acceptOperationInventory(ctx, cmd, report))
		require.Contains(t, call("GET", "/operations/"+next, "", teacher).Body.String(), `"state":"superseded"`)
		var receipts int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM mdm_inventory_receipts WHERE device_id=$1`, ios).Scan(&receipts))
		require.Equal(t, 1, receipts)
		page := call("GET", "/devices/"+ios.String()+"/operations", "", teacher)
		require.Equal(t, 200, page.Code, page.Body.String())
		require.False(t, strings.Contains(page.Body.String(), "plist"))
	})

	t.Run("overview receipt preserves aggregate acceptance without another collection", func(t *testing.T) {
		key := uuid.NewString()
		first := call("POST", "/overview/usage-refresh", key, teacher)
		require.Equal(t, 202, first.Code, first.Body.String())
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM screen_time_requests WHERE device_id=$1`, device).Scan(&count))
		before := count
		repeated := call("POST", "/overview/usage-refresh", key, teacher)
		require.Equal(t, 202, repeated.Code, repeated.Body.String())
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM screen_time_requests WHERE device_id=$1`, device).Scan(&count))
		require.Equal(t, before, count)
		lookup := call("GET", "/operations/lookup?client_request_id="+key, "", teacher)
		require.Equal(t, 200, lookup.Code, lookup.Body.String())
		require.Contains(t, lookup.Body.String(), `"confirmed":true`)
		conflict := call("POST", "/devices/"+device.String()+"/vpn-recovery", key, teacher)
		require.Equal(t, 409, conflict.Code)
	})
	t.Run("composite status preserves partial progress", func(t *testing.T) {
		ios := uuid.New()
		enrollment := "fixture-status-" + ios.String()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,ios_enrollment_generation,management_ready_at) VALUES($1,$2,$3,'ios',gen_random_uuid(),now())`, ios, student, enrollment)
		require.NoError(t, err)
		id := operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/refresh", uuid.NewString(), teacher))
		var root, child uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT mdm_command_id FROM device_operations WHERE operation_id=$1`, id).Scan(&root))
		require.NoError(t, pool.QueryRow(ctx, `SELECT command_uuid FROM device_operation_commands WHERE operation_id=$1`, id).Scan(&child))
		cmd := mdmCommandRow{CommandUUID: root, DeviceID: ios, EnrollmentID: enrollment, RequestType: "ProfileList", Purpose: CommandPurposeProfileList}
		require.NoError(t, acceptProfileInventory(ctx, cmd, commandReport{Status: "Acknowledged", ProfileListPresent: true}))
		result := call("GET", "/operations/"+id, "", teacher)
		require.Equal(t, 200, result.Code, result.Body.String())
		require.Contains(t, result.Body.String(), `"state":"verifying"`)
		require.NoError(t, markCommandFailed(ctx, child, "fixture_device_error"))
		result = call("GET", "/operations/"+id, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"partial"`)
		page := call("GET", "/devices/"+ios.String()+"/operations", "", teacher)
		require.Equal(t, 200, page.Code, page.Body.String())
		require.Equal(t, 1, strings.Count(page.Body.String(), `"kind":"ios_status"`))
	})

	t.Run("DNS report retains an unsuccessful protection outcome", func(t *testing.T) {
		_, err := pool.Exec(ctx, `UPDATE devices SET protection_health='{"dns_protection":"degraded"}' WHERE id=$1`, device)
		require.NoError(t, err)
		id := operationIDFrom(t, call("POST", "/devices/"+device.String()+"/dns-retry", uuid.NewString(), teacher))
		var source uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT dns_retry_id FROM device_operations WHERE operation_id=$1`, id).Scan(&source))
		report := func(status string) {
			body := MustMarshal(DNSRetryReport{RequestID: source, Status: status})
			request := httptest.NewRequest("POST", "/report", strings.NewReader(string(body)))
			request.Header.Set("X-Device-ID", security.GenerateDeviceToken(device.String(), jwtSecret()))
			response := httptest.NewRecorder()
			HandleDNSRetryReport(response, request)
			require.Equal(t, 200, response.Code, response.Body.String())
		}
		report("checking")
		report("still_degraded")
		result := call("GET", "/operations/"+id, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"responded_without_verification"`)
		require.Contains(t, result.Body.String(), `"result_code":"still_degraded"`)
		require.NoError(t, pool.QueryRow(ctx, `SELECT version FROM device_operations WHERE operation_id=$1`, id).Scan(&version))
		before := version
		report("received")
		report("recovered")
		require.NoError(t, pool.QueryRow(ctx, `SELECT version FROM device_operations WHERE operation_id=$1`, id).Scan(&version))
		require.Equal(t, before, version)
	})
	t.Run("trusted profile repair uses encrypted existing source and observed evidence", func(t *testing.T) {
		configureRelayIdentity(t)
		ios, generation := uuid.New(), uuid.New()
		enrollment := "fixture-repair-" + ios.String()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,ios_enrollment_generation,management_ready_at) VALUES($1,$2,$3,'ios',$4,now())`, ios, student, enrollment, generation)
		require.NoError(t, err)
		require.NoError(t, pool.QueryRow(ctx, `SELECT ios_enrollment_generation FROM devices WHERE id=$1`, ios).Scan(&generation))
		_, err = pool.Exec(ctx, `INSERT INTO mdm_inventory(device_id,payload,captured_at) VALUES($1,'{"OSVersion":"26.0"}',now())`, ios)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO ios_relay_devices(device_id,runtime_override) VALUES($1,'enabled')`, ios)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO ios_profile_repair_devices(device_id,runtime_override) VALUES($1,'enabled')`, ios)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO mdm_profile_list_inventory(device_id,captured_at,generation) VALUES($1,now(),$2)`, ios, generation)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO ios_profile_integrity(device_id,generation,identifier,ownership,state,observed_at,first_drift_at) VALUES($1,$2,'com.vidi.ios.relay','managed','missing',now(),now())`, ios, generation)
		require.NoError(t, err)
		allowed, checkErr := profileRepairAllowed(ctx, dbForContext(ctx), ios)
		require.NoError(t, checkErr)
		require.True(t, allowed)
		status, checkErr := loadRelayStatus(ctx, dbForContext(ctx), ios)
		require.NoError(t, checkErr)
		t.Logf("fixture desired=%s profile=%s infrastructure=%v", status.Desired.Mode, status.ProfileState, relayInfrastructureReady())
		key := uuid.NewString()
		id := operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/profile-repair", key, teacher))
		require.Equal(t, id, operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/profile-repair", key, teacher)))
		var command uuid.UUID
		var body, desired string
		require.NoError(t, pool.QueryRow(ctx, `SELECT o.mdm_command_id,c.plist,r.desired_uuid FROM device_operations o JOIN mdm_commands c ON c.command_uuid=o.mdm_command_id JOIN ios_relay_devices r ON r.device_id=o.device_id WHERE o.operation_id=$1`, id).Scan(&command, &body, &desired))
		require.True(t, relaysecure.IsCommand([]byte(body)), "expected encrypted Relay command envelope")
		require.False(t, strings.Contains(body, "PayloadContent"), "private profile body must remain encrypted")
		require.NoError(t, updateCommandState(ctx, command, CommandStateAcked, ""))
		result := call("GET", "/operations/"+id, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"verifying"`)
		require.NotContains(t, result.Body.String(), command.String())
		refresh := operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/refresh", uuid.NewString(), teacher))
		var inventory uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT mdm_command_id FROM device_operations WHERE operation_id=$1`, refresh).Scan(&inventory))
		cmd := mdmCommandRow{CommandUUID: inventory, DeviceID: ios, EnrollmentID: enrollment, RequestType: "ProfileList", Purpose: CommandPurposeProfileList}
		require.NoError(t, acceptProfileInventory(ctx, cmd, commandReport{Status: "Acknowledged", ProfileListPresent: true, ProfileList: []reportedProfile{{Identifier: "com.vidi.ios.relay", UUID: desired}}}))
		result = call("GET", "/operations/"+id, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"verified"`)
		require.Contains(t, result.Body.String(), `"evidence":"observed_profile"`)
		// Manual eligibility (45 minutes) cannot override Relay's fresher gate.
		_, err = pool.Exec(ctx, `UPDATE mdm_commands SET state='failed',created_at=now()-interval '40 minutes',acknowledged_at=NULL WHERE command_uuid=$1`, command)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE ios_profile_integrity SET state='missing',observed_at=now()-interval '30 minutes',first_drift_at=now()-interval '30 minutes',repair_command_uuid=$1 WHERE device_id=$2`, command, ios)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE mdm_profile_list_inventory SET captured_at=now()-interval '30 minutes' WHERE device_id=$1`, ios)
		require.NoError(t, err)
		allowed, checkErr = profileRepairAllowed(ctx, dbForContext(ctx), ios)
		require.NoError(t, checkErr)
		require.True(t, allowed)
		noChangeKey := uuid.NewString()
		noChange := call("POST", "/devices/"+ios.String()+"/ios/profile-repair", noChangeKey, teacher)
		require.Equal(t, http.StatusOK, noChange.Code, noChange.Body.String())
		require.NotContains(t, noChange.Body.String(), id)
		lookup := call("GET", "/operations/lookup?client_request_id="+noChangeKey, "", teacher)
		require.Equal(t, http.StatusOK, lookup.Code)
		require.Contains(t, lookup.Body.String(), `"result_code":"no_change"`)
		require.Contains(t, lookup.Body.String(), `"confirmed":true`)
		require.Equal(t, http.StatusOK, call("POST", "/devices/"+ios.String()+"/ios/profile-repair", noChangeKey, teacher).Code)
		require.Equal(t, http.StatusOK, call("POST", "/devices/"+ios.String()+"/ios/profile-repair", "", teacher).Code)
	})
	t.Run("Core restart and lost NanoMDM acceptance recover the same full inventory", func(t *testing.T) {
		nano := newNanoComplianceFixture(t, false)
		ios := uuid.New()
		enrollment := "fixture-dispatch-" + ios.String()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,management_ready_at) VALUES($1,$2,$3,'ios',now())`, ios, student, enrollment)
		require.NoError(t, err)
		var enqueues atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			enqueues.Add(1)
			raw, e := io.ReadAll(io.LimitReader(r.Body, 65536))
			if e != nil {
				w.WriteHeader(500)
				return
			}
			var command struct {
				CommandUUID string `plist:"CommandUUID"`
			}
			if plistUnmarshal(raw, &command) != nil {
				w.WriteHeader(400)
				return
			}
			_, e = nano.writer.Exec(r.Context(), `INSERT INTO devices(id,authenticate,authenticate_at) VALUES($1,'fixture',now()) ON CONFLICT DO NOTHING; INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES($1,$1,'Device','fixture','fixture','00',now()) ON CONFLICT DO NOTHING; INSERT INTO commands(command_uuid,request_type,command) VALUES($2,'InstalledApplicationList',$3) ON CONFLICT DO NOTHING; INSERT INTO enrollment_queue(id,command_uuid) VALUES($1,$2) ON CONFLICT DO NOTHING`, pgx.QueryExecModeSimpleProtocol, enrollment, command.CommandUUID, string(raw))
			if e != nil {
				t.Errorf("fixture enqueue failed: %v", e)
			}
			w.WriteHeader(503) // Nano committed; its HTTP acceptance was lost.
		}))
		defer server.Close()
		oldURL := nanomdmApiUrl
		nanomdmApiUrl = server.URL
		t.Cleanup(func() { nanomdmApiUrl = oldURL })
		key := uuid.NewString()
		executable, e := os.Executable()
		require.NoError(t, e)
		receiptFile := filepath.Join(t.TempDir(), "accepted-operation")
		child := exec.CommandContext(ctx, executable, "-test.run=^TestDeviceOperationAcceptanceProcess$", "-test.timeout=30s")
		child.Env = append(os.Environ(), "VIDI_OPERATION_CHILD_DSN="+dsn, "VIDI_OPERATION_CHILD_TEACHER="+teacher.String(), "VIDI_OPERATION_CHILD_DEVICE="+ios.String(), "VIDI_OPERATION_CHILD_KEY="+key, "VIDI_OPERATION_CHILD_RECEIPT="+receiptFile)
		output, e := child.CombinedOutput()
		require.NoError(t, e, string(output))
		public, e := os.ReadFile(receiptFile)
		require.NoError(t, e)
		id := string(public)
		require.Regexp(t, publicOperationID, id)
		require.Zero(t, enqueues.Load(), "accepting process exited before transport")
		var command uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT mdm_command_id FROM device_operations WHERE operation_id=$1`, id).Scan(&command))
		// The accepting process is gone. Reconstruct Core's pool and dispatcher
		// from source rows, then inject an accepted delivery with a lost response.
		reopened, e := pgxpool.New(ctx, dsn)
		require.NoError(t, e)
		defer reopened.Close()
		beforePool := db.Pool
		db.Pool = &db.ScopedPool{Pool: reopened}
		defer func() { db.Pool = beforePool }()
		require.Equal(t, id, operationIDFrom(t, call("POST", "/devices/"+ios.String()+"/ios/apps/refresh", key, teacher)))
		_, err = pool.Exec(ctx, `UPDATE mdm_commands SET read_dispatch_after=now()-interval '1 second' WHERE command_uuid=$1`, command)
		require.NoError(t, err)
		recoveryStarted := time.Now()
		require.ErrorIs(t, dispatchTrackedReadCommand(ctx, command), errTransientNanoEnqueue)
		require.EqualValues(t, 1, enqueues.Load())
		_, err = pool.Exec(ctx, `UPDATE mdm_commands SET read_dispatch_after=now()-interval '1 second' WHERE command_uuid=$1`, command)
		require.NoError(t, err)
		var workers sync.WaitGroup
		failures := make(chan error, 2)
		for range 2 {
			workers.Add(1)
			go func() { defer workers.Done(); failures <- dispatchTrackedReadCommand(ctx, command) }()
		}
		workers.Wait()
		close(failures)
		for err := range failures {
			require.NoError(t, err)
		}
		require.EqualValues(t, 1, enqueues.Load(), "accepted OS work is not enqueued twice")
		raw := fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict><key>CommandUUID</key><string>%s</string><key>Status</key><string>Acknowledged</string><key>InstalledApplicationList</key><array/></dict></plist>`, command)
		_, err = nano.writer.Exec(ctx, `INSERT INTO command_results(id,command_uuid,status,result) VALUES($1,$2,'Acknowledged',$3)`, enrollment, command.String(), raw)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE mdm_commands SET read_dispatch_after=now()-interval '1 second' WHERE command_uuid=$1`, command)
		require.NoError(t, err)
		require.NoError(t, dispatchTrackedReadCommand(ctx, command))
		result := call("GET", "/operations/"+id, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"verified"`)
		require.Contains(t, result.Body.String(), `"evidence":"committed_snapshot"`)
		require.NoError(t, dispatchTrackedReadCommand(ctx, command))
		require.EqualValues(t, 1, enqueues.Load())
		t.Logf("operation fixture convergence after process exit, lost enqueue response, two claims and durable empty result: %s (retry eligibility advanced explicitly; not production latency)", time.Since(recoveryStarted))
	})

	t.Run("Android authenticated results and enrollment fencing", func(t *testing.T) {
		id := uuid.New()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,protection_health) VALUES($1,$2,$3,'android','{"vpn_recovery":{"capability_version":2}}')`, id, student, "fixture-android-"+id.String())
		require.NoError(t, err)
		screen := operationIDFrom(t, call("POST", "/devices/"+id.String()+"/screen-time/requests", uuid.NewString(), teacher))
		pending, err := PendingScreenTimeRequest(ctx, id, time.Now())
		require.NoError(t, err)
		require.NotNil(t, pending)
		report := func(handler http.HandlerFunc, body string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("POST", "/fixture-report", strings.NewReader(body))
			req.Header.Set("X-Device-ID", security.GenerateDeviceToken(id.String(), jwtSecret()))
			response := httptest.NewRecorder()
			handler(response, req)
			return response
		}
		result := report(HandleScreenTimeCheckin, fmt.Sprintf(`{"request_id":"%s","status":"completed","apps":[]}`, pending.ID))
		require.Equal(t, 200, result.Code, result.Body.String())
		require.Contains(t, call("GET", "/operations/"+screen, "", teacher).Body.String(), `"evidence":"committed_snapshot"`)
		vpn := operationIDFrom(t, call("POST", "/devices/"+id.String()+"/vpn-recovery", uuid.NewString(), teacher))
		recovery, err := pendingVPNRecovery(ctx, id, time.Now())
		require.NoError(t, err)
		require.NotNil(t, recovery)
		for _, state := range []string{"received", "recovering", "succeeded"} {
			result = report(HandleVPNRecoveryReport, fmt.Sprintf(`{"request_id":"%s","status":"%s","tunnel_active":true}`, recovery.ID, state))
			require.Equal(t, 200, result.Code, result.Body.String())
		}
		require.Contains(t, call("GET", "/operations/"+vpn, "", teacher).Body.String(), `"state":"verified"`)
		old := operationIDFrom(t, call("POST", "/devices/"+id.String()+"/screen-time/requests", uuid.NewString(), teacher))
		pending, err = PendingScreenTimeRequest(ctx, id, time.Now())
		require.NoError(t, err)
		require.NotNil(t, pending)
		_, err = pool.Exec(ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, id)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE devices SET removed_at=NULL,enrolled_at=now(),media_enrollment_generation=gen_random_uuid() WHERE id=$1`, id)
		require.NoError(t, err)
		require.Contains(t, call("GET", "/operations/"+old, "", teacher).Body.String(), `"state":"superseded"`)
		waiting, err := PendingScreenTimeRequest(ctx, id, time.Now())
		require.NoError(t, err)
		require.Nil(t, waiting)
		result = report(HandleScreenTimeCheckin, fmt.Sprintf(`{"request_id":"%s","status":"completed","apps":[]}`, pending.ID))
		require.Equal(t, 409, result.Code, result.Body.String())
	})
	t.Run("iOS lock acknowledgement cannot imply physical verification or override unlock", func(t *testing.T) {
		id := uuid.New()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,management_ready_at) VALUES($1,$2,$3,'ios',now())`, id, student, "fixture-lock-"+id.String())
		require.NoError(t, err)
		op := operationIDFrom(t, call("POST", "/devices/"+id.String()+"/lock", uuid.NewString(), teacher))
		var command uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT command_uuid FROM device_operation_commands WHERE operation_id=$1`, op).Scan(&command))
		require.NoError(t, updateCommandState(ctx, command, CommandStateAcked, ""))
		result := call("GET", "/operations/"+op, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"responded_without_verification"`)
		require.Contains(t, result.Body.String(), `"evidence":"os_acknowledgement"`)
		unlock := operationIDFrom(t, call("POST", "/devices/"+id.String()+"/unlock", uuid.NewString(), teacher))
		require.Contains(t, call("GET", "/operations/"+unlock, "", teacher).Body.String(), `"result_code":"desired_state_cleared"`)
		require.NoError(t, updateCommandState(ctx, command, CommandStateAcked, ""))
		require.Contains(t, call("GET", "/operations/"+op, "", teacher).Body.String(), `"state":"superseded"`)
	})
	t.Run("desired profile removal is durable and requires observed absence", func(t *testing.T) {
		id := uuid.New()
		enrollment := "fixture-remove-" + id.String()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,management_ready_at) VALUES($1,$2,$3,'ios',now())`, id, student, enrollment)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO mdm_inventory(device_id,payload,captured_at) VALUES($1,'{"OSVersion":"26.0"}',now()); INSERT INTO ios_relay_devices(device_id,runtime_override) VALUES($1,'disabled'); INSERT INTO mdm_profile_list_inventory(device_id,captured_at,generation) SELECT id,now(),ios_enrollment_generation FROM devices WHERE id=$1; INSERT INTO mdm_profiles(device_id,identifier,installed,observed_payload_identifier,observed_payload_uuid,installed_at) VALUES($1,'com.vidi.ios.relay',true,'com.vidi.ios.relay','fixture-obsolete-profile',now());`, pgx.QueryExecModeSimpleProtocol, id)
		require.NoError(t, err)
		key := uuid.NewString()
		op := operationIDFrom(t, call("POST", "/devices/"+id.String()+"/ios/reconcile", key, teacher))
		require.Equal(t, op, operationIDFrom(t, call("POST", "/devices/"+id.String()+"/ios/reconcile", key, teacher)))
		var command uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT mdm_command_id FROM device_operations WHERE operation_id=$1`, op).Scan(&command))
		require.NoError(t, updateCommandState(ctx, command, CommandStateAcked, ""))
		require.Contains(t, call("GET", "/operations/"+op, "", teacher).Body.String(), `"state":"verifying"`)
		status := operationIDFrom(t, call("POST", "/devices/"+id.String()+"/ios/refresh", uuid.NewString(), teacher))
		var snapshot uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT mdm_command_id FROM device_operations WHERE operation_id=$1`, status).Scan(&snapshot))
		require.NoError(t, acceptProfileInventory(ctx, mdmCommandRow{CommandUUID: snapshot, DeviceID: id, EnrollmentID: enrollment, RequestType: "ProfileList", Purpose: CommandPurposeProfileList}, commandReport{Status: "Acknowledged", ProfileListPresent: true}))
		result := call("GET", "/operations/"+op, "", teacher)
		require.Contains(t, result.Body.String(), `"state":"verified"`)
		require.Contains(t, result.Body.String(), `"evidence":"observed_profile"`)
	})

	t.Run("compact page query budget and public reference privacy", func(t *testing.T) {
		_, err := pool.Exec(ctx, `INSERT INTO screen_time_requests(device_id,requested_by,status,expires_at,range_start,range_end,completed_at,captured_at,total_foreground_ms) SELECT $1,$2,'completed',now()+interval '10 minutes',now()-interval '1 hour',now(),now(),now(),0 FROM generate_series(1,60)`, device, teacher)
		require.NoError(t, err)
		var ref uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT panel_ref FROM devices WHERE id=$1`, device).Scan(&ref))
		public := "dvc_" + strings.ReplaceAll(ref.String(), "-", "")
		for _, limit := range []string{"20", "50"} {
			counter := &countingDB{DB: db.Pool}
			router := chi.NewRouter()
			router.Get("/devices/{id}/operations", HandleTeacherDeviceOperations)
			req := httptest.NewRequest("GET", "/devices/"+device.String()+"/operations?limit="+limit, nil)
			req = req.WithContext(context.WithValue(withDBPool(req.Context(), counter), ctxTeacherKey{}, teacherCtx{ID: teacher, Role: "teacher"}))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			require.Equal(t, 200, response.Code, response.Body.String())
			require.LessOrEqual(t, len(counter.queries), 12)
			require.Zero(t, counter.execs)
			var envelope struct {
				Data struct {
					Items  []deviceOperation `json:"items"`
					Active []deviceOperation `json:"active"`
					Next   string            `json:"next_cursor"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
			require.Len(t, envelope.Data.Items, map[string]int{"20": 20, "50": 50}[limit])
			require.NotEmpty(t, envelope.Data.Next)
			require.NotEmpty(t, envelope.Data.Active, "pending sources must survive a full page of newer completed history")
			t.Logf("status limit=%s handler data queries=%d, writes=%d (auth/reference projection excluded)", limit, len(counter.queries), counter.execs)
		}
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": teacher.String(), "ver": 0, "exp": time.Now().Add(time.Minute).Unix()}).SignedString([]byte(jwtSecret()))
		require.NoError(t, err)
		// Count the actual authenticated/public-reference route separately from
		// the bounded handler reads above, including gate/projection queries.
		queryCounter := &realtimeQueryCounter{}
		config := pool.Config().Copy()
		config.ConnConfig.Tracer = queryCounter
		measuredPool, err := pgxpool.NewWithConfig(ctx, config)
		require.NoError(t, err)
		previousPool := db.Pool
		db.Pool = &db.ScopedPool{Pool: measuredPool}
		defer func() { db.Pool = previousPool; measuredPool.Close() }()
		router := chi.NewRouter()
		router.With(RequireTeacher).Get("/devices/{id}/operations", HandleTeacherDeviceOperations)
		req := httptest.NewRequest("GET", "/devices/"+public+"/operations", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		require.Equal(t, 200, response.Code, response.Body.String())
		require.Contains(t, response.Body.String(), public)
		require.NotContains(t, response.Body.String(), device.String())
		require.NotContains(t, response.Body.String(), "command_uuid")
		require.NotContains(t, response.Body.String(), "enrollment")
		t.Logf("authenticated public-reference status page: total queries=%d, handler=5, middleware/ownership/privacy=%d", queryCounter.count.Load(), queryCounter.count.Load()-5)
	})
	t.Run("developer follows a public reference and sees internal IDs", func(t *testing.T) {
		developer := uuid.New()
		_, err := pool.Exec(ctx, `INSERT INTO users(id,password_hash,role) VALUES($1,'fixture','dev')`, developer)
		require.NoError(t, err)
		var ref uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT panel_ref FROM devices WHERE id=$1`, device).Scan(&ref))
		public := "dvc_" + strings.ReplaceAll(ref.String(), "-", "")
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": developer.String(), "ver": 0, "exp": time.Now().Add(time.Minute).Unix()}).SignedString([]byte(jwtSecret()))
		require.NoError(t, err)
		router := chi.NewRouter()
		router.With(RequireTeacher).Get("/devices/{id}/operations", HandleTeacherDeviceOperations)
		for path, code := range map[string]int{
			"/devices/" + public + "/operations":                      200,
			"/devices/" + device.String() + "/operations":             200,
			"/devices/dvc_" + strings.Repeat("0", 32) + "/operations": 400,
		} {
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			require.Equal(t, code, response.Code, path+": "+response.Body.String())
			if code == 200 {
				require.Contains(t, response.Body.String(), device.String())
				require.NotContains(t, response.Body.String(), public)
			}
		}
	})
	t.Run("committed operation hint through authenticated v2 socket", func(t *testing.T) {
		oldHub := GlobalHub
		GlobalHub = NewHub()
		defer func() { GlobalHub = oldHub }()
		t.Setenv("DATABASE_URL", dsn)
		t.Setenv("WS_ALLOWED_ORIGINS", "https://fixture.example")
		notifications, cancel := context.WithCancel(ctx)
		stopped := make(chan struct{})
		go func() { defer close(stopped); operationNotificationSession(notifications) }()
		defer func() { cancel(); <-stopped }()
		require.Eventually(t, func() bool {
			var n int
			err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE application_name='vidi-operation-hints' AND query='LISTEN vidi_device_operation'`).Scan(&n)
			return err == nil && n > 0
		}, 5*time.Second, 10*time.Millisecond)
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": teacher.String(), "ver": 0, "exp": time.Now().Add(time.Minute).Unix()}).SignedString([]byte(jwtSecret()))
		require.NoError(t, err)
		server := httptest.NewServer(http.HandlerFunc(HandleWebSocket))
		defer server.Close()
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), http.Header{"Origin": []string{"https://fixture.example"}})
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
		require.NoError(t, conn.WriteJSON(map[string]any{"type": "auth", "token": token, "protocol_version": 2}))
		var message map[string]any
		require.NoError(t, conn.ReadJSON(&message))
		require.Equal(t, "auth_ok", message["type"])
		var ref uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT panel_ref FROM devices WHERE id=$1`, device).Scan(&ref))
		public := "dvc_" + strings.ReplaceAll(ref.String(), "-", "")
		require.NoError(t, conn.WriteJSON(map[string]any{"type": "subscriptions_set", "generation": 1, "subscriptions": []any{map[string]any{"topic": "operation_updated", "scope": map[string]string{"device": public}}}}))
		require.NoError(t, conn.ReadJSON(&message))
		require.Equal(t, "subscriptions_ack", message["type"])
		id := operationIDFrom(t, call("POST", "/devices/"+device.String()+"/unlock", uuid.NewString(), teacher))
		for attempt := 0; attempt < 8; attempt++ {
			_, raw, err := conn.ReadMessage()
			require.NoError(t, err)
			require.NotContains(t, string(raw), device.String())
			require.NotContains(t, string(raw), "command_uuid")
			if strings.Contains(string(raw), id) {
				require.Contains(t, string(raw), "operation_updated")
				require.Contains(t, string(raw), public)
				return
			}
		}
		t.Fatal("committed operation identity was not delivered")
	})

	t.Run("legacy metadata discovery transfer and device deletion", func(t *testing.T) {
		target, newOwner := uuid.New(), uuid.New()
		_, err := pool.Exec(ctx, `INSERT INTO users(id,password_hash,role) VALUES($1,'fixture','teacher')`, newOwner)
		require.NoError(t, err)
		pupil := uuid.New()
		_, err = pool.Exec(ctx, `INSERT INTO users(id,password_hash,role,created_by) VALUES($1,'fixture','student',$2)`, pupil, teacher)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform) VALUES($1,$2,$3,'android')`, target, pupil, "legacy-"+target.String())
		require.NoError(t, err)
		op := operationIDFrom(t, call("POST", "/devices/"+target.String()+"/screen-time/requests", uuid.NewString(), teacher))
		var source uuid.UUID
		require.NoError(t, pool.QueryRow(ctx, `SELECT screen_time_id FROM device_operations WHERE operation_id=$1`, op).Scan(&source))
		_, err = pool.Exec(ctx, `DELETE FROM device_operations WHERE operation_id=$1`, op)
		require.NoError(t, err)
		// Execute the exact migration discovery section over source records with no
		// metadata. All domain tables came from the real production migration chain.
		sql, err := os.ReadFile("../db/device_operations.sql")
		require.NoError(t, err)
		discovery := strings.Split(strings.Split(string(sql), "-- Metadata-only discovery.")[1], "-- PostgreSQL delivers NOTIFY")[0]
		discovery = discovery[strings.Index(discovery, "INSERT INTO device_operations"):]
		_, err = pool.Exec(ctx, discovery)
		require.NoError(t, err)
		require.NoError(t, pool.QueryRow(ctx, `SELECT operation_id FROM device_operations WHERE screen_time_id=$1`, source).Scan(&op))
		_, err = pool.Exec(ctx, discovery)
		require.NoError(t, err)
		var repeated string
		require.NoError(t, pool.QueryRow(ctx, `SELECT operation_id FROM device_operations WHERE screen_time_id=$1`, source).Scan(&repeated))
		require.Equal(t, op, repeated)
		var sources int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM screen_time_requests WHERE device_id=$1`, target).Scan(&sources))
		require.Equal(t, 1, sources)
		_, err = pool.Exec(ctx, `UPDATE users SET created_by=$2 WHERE id=$1`, pupil, newOwner)
		require.NoError(t, err)
		require.Equal(t, 404, call("GET", "/operations/"+op, "", teacher).Code)
		require.Equal(t, 200, call("GET", "/operations/"+op, "", newOwner).Code)
		_, err = pool.Exec(ctx, `DELETE FROM devices WHERE id=$1`, target)
		require.NoError(t, err)
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM device_operations WHERE operation_id=$1`, op).Scan(&sources))
		require.Zero(t, sources)
		require.Equal(t, 404, call("GET", "/operations/"+op, "", newOwner).Code)
	})
	t.Run("persistent iOS Secure Lock", func(t *testing.T) {
		testPersistentIOSSecureLock(t, pool, student, teacher, call)
	})
	measureRealtimePostgres(t, pool)
	t.Logf("production-chain operations probe: acceptance, receipt replay, status, ownership, version, source retention; %s", time.Now().UTC().Format(time.RFC3339))
}

// A real separate process accepts and exits before transport. It shares no Go
// heap, pool, hub, timers or operation state with the recovering process.
func TestDeviceOperationAcceptanceProcess(t *testing.T) {
	dsn := os.Getenv("VIDI_OPERATION_CHILD_DSN")
	if dsn == "" {
		t.Skip("restart fixture child only")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	db.Pool = &db.ScopedPool{Pool: pool}
	db.NanoMDMPool = nil
	teacher := uuid.MustParse(os.Getenv("VIDI_OPERATION_CHILD_TEACHER"))
	router := chi.NewRouter()
	router.Post("/devices/{id}/ios/apps/refresh", HandleTeacherRefreshIOSApps)
	router.Post("/devices/{id}/lock", HandleTeacherLockDevice)
	action := os.Getenv("VIDI_OPERATION_CHILD_ACTION")
	if action == "" {
		action = "ios/apps/refresh"
	}
	request := httptest.NewRequest("POST", "/devices/"+os.Getenv("VIDI_OPERATION_CHILD_DEVICE")+"/"+action, nil)
	request.Header.Set("Idempotency-Key", os.Getenv("VIDI_OPERATION_CHILD_KEY"))
	request = request.WithContext(context.WithValue(ctx, ctxTeacherKey{}, teacherCtx{ID: teacher, Role: "teacher", ActorID: teacher, ActorRole: "teacher"}))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	require.Equal(t, 202, response.Code, response.Body.String())
	var envelope struct {
		Meta struct {
			Operation struct {
				ID string `json:"operation_id"`
			} `json:"operation"`
		} `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
	require.Regexp(t, publicOperationID, envelope.Meta.Operation.ID)
	require.NoError(t, os.WriteFile(os.Getenv("VIDI_OPERATION_CHILD_RECEIPT"), []byte(envelope.Meta.Operation.ID), 0600))
	os.Exit(0) // Deliberately bypass process cleanup, like a crash after commit.
}
