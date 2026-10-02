//go:build integration

package api

import (
	"context"
	"encoding/base64"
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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"core/internal/db"
)

// Invoked by the existing real Alembic + Core migration-chain probe. Transport
// writes to the verbatim pinned NanoMDM schema with its production reader view;
// command results go through the actual authenticated-result parsing path.
func testPersistentIOSSecureLock(t *testing.T, pool *pgxpool.Pool, student, teacher uuid.UUID,
	call func(string, string, string, uuid.UUID) *httptest.ResponseRecorder) {
	ctx := context.Background()
	oldWebhookKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secure-lock-fixture"
	defer func() { nanomdmWebhookKey = oldWebhookKey }()
	deliveryGate := httptest.NewServer(http.HandlerFunc(HandleIOSLockDelivery))
	defer deliveryGate.Close()
	nano := newNanoComplianceFixture(t, false)
	storage, err := os.ReadFile("../../../mdm/secure-lock-storage.sql")
	require.NoError(t, err)
	var schema, role string
	require.NoError(t, nano.writer.QueryRow(ctx, "SELECT current_schema()").Scan(&schema))
	require.NoError(t, nano.reader.QueryRow(ctx, "SELECT current_user").Scan(&role))
	// Only the namespace changes for the isolated NanoMDM schema.
	_, err = nano.writer.Exec(ctx, strings.ReplaceAll(string(storage), "search_path=public,pg_temp", "search_path="+schema+",pg_temp"))
	require.NoError(t, err)
	_, err = nano.writer.Exec(ctx, `GRANT EXECUTE ON FUNCTION vidi_cancel_lock_command(text,text) TO `+role)
	require.NoError(t, err)
	var failing atomic.Bool
	var enqueues, pushes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			pushes.Add(1)
		} else {
			enqueues.Add(1)
		}
		if failing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodPut {
			body, e := io.ReadAll(r.Body)
			if e != nil {
				t.Error(e)
				w.WriteHeader(500)
				return
			}
			var command struct{ CommandUUID string }
			if e = plistUnmarshal(body, &command); e != nil {
				t.Error(e)
				w.WriteHeader(500)
				return
			}
			enrollment := strings.TrimPrefix(r.URL.Path, "/v1/enqueue/")
			_, e = nano.writer.Exec(ctx, `INSERT INTO commands(command_uuid,request_type,command) VALUES($1,'DeviceLock',$2) ON CONFLICT DO NOTHING`, command.CommandUUID, string(body))
			if e == nil {
				_, e = nano.writer.Exec(ctx, `INSERT INTO enrollment_queue(id,command_uuid) VALUES($1,$2) ON CONFLICT DO NOTHING`, enrollment, command.CommandUUID)
			}
			if e != nil {
				t.Error(e)
				w.WriteHeader(500)
				return
			}
		}
		// APNs acceptance remains transport evidence only.
		_, _ = w.Write([]byte(`{"push_result":"accepted"}`))
	}))
	defer server.Close()
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = server.URL
	defer func() { nanomdmApiUrl = oldURL }()
	newDevice := func(t *testing.T) uuid.UUID {
		t.Helper()
		id := uuid.New()
		_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,ios_enrollment_generation,management_ready_at) VALUES($1,$2,$3,'ios',gen_random_uuid(),now())`, id, student, id.String())
		require.NoError(t, err)
		_, err = nano.writer.Exec(ctx, `INSERT INTO devices(id,authenticate,authenticate_at) VALUES($1,'fixture',now())`, id.String())
		require.NoError(t, err)
		_, err = nano.writer.Exec(ctx, `INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES($1,$1,'Device','test','test','00',now())`, id.String())
		require.NoError(t, err)
		return id
	}
	lock := func(t *testing.T, id uuid.UUID) mdmCommandRow {
		t.Helper()
		response := call("POST", "/devices/"+id.String()+"/lock", "", teacher)
		require.Equal(t, 202, response.Code, response.Body.String())
		var command string
		require.NoError(t, pool.QueryRow(ctx, `SELECT c.command_uuid::text FROM mdm_commands c JOIN devices d ON d.id=c.device_id WHERE c.device_id=$1 AND c.desired_revision=d.lock_revision AND c.purpose='ios:DeviceLock' ORDER BY c.created_at DESC LIMIT 1`, id).Scan(&command))
		c, err := lookupCommandByUUID(ctx, command)
		require.NoError(t, err)
		return c
	}
	ack := func(t *testing.T, c mdmCommandRow, status string) {
		t.Helper()
		raw := fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict><key>CommandUUID</key><string>%s</string><key>Status</key><string>%s</string></dict></plist>`, c.CommandUUID, status)
		_, err := nano.writer.Exec(ctx, `INSERT INTO command_results(id,command_uuid,status,result) SELECT $1::text,$2::text,$3::text,$4::text FROM commands WHERE command_uuid=$2::text ON CONFLICT(id,command_uuid) DO UPDATE SET status=EXCLUDED.status,result=EXCLUDED.result`, c.EnrollmentID, c.CommandUUID.String(), status, raw)
		require.NoError(t, err)
		payload, _ := json.Marshal(map[string]any{"topic": "mdm.Connect", "acknowledge_event": map[string]any{"command_uuid": c.CommandUUID.String(), "status": status, "enrollment_id": c.EnrollmentID, "raw_payload": base64.StdEncoding.EncodeToString([]byte(raw))}})
		require.NoError(t, handleAcknowledge(ctx, payload, c.EnrollmentID))
	}
	ready := func(t *testing.T, c mdmCommandRow) {
		t.Helper()
		_, err := pool.Exec(ctx, `UPDATE mdm_commands SET completed_at=clock_timestamp()-interval '6 seconds',read_dispatch_after=clock_timestamp()-interval '1 second' WHERE command_uuid=$1`, c.CommandUUID)
		require.NoError(t, err)
	}
	count := func(t *testing.T, query string, args ...any) int {
		t.Helper()
		var n int
		require.NoError(t, pool.QueryRow(ctx, query, args...).Scan(&n))
		return n
	}

	t.Run("initial ACK cadence fresh UUID single outstanding and bounded history", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		require.Equal(t, "DeviceLock", c.RequestType)
		require.Equal(t, int64(1), c.DesiredRevision)
		var queued int
		require.NoError(t, nano.writer.QueryRow(ctx, `SELECT count(*) FROM enrollment_queue WHERE id=$1`, id.String()).Scan(&queued))
		require.Equal(t, 1, queued)
		for range 20 {
			// Neither APNs success nor a repeated scan creates another command.
			same, err := prepareIOSLockCommand(ctx, id)
			require.NoError(t, err)
			require.Equal(t, c.CommandUUID, same)
			ack(t, c, "Acknowledged")
			notYet, err := prepareIOSLockCommand(ctx, id)
			require.NoError(t, err)
			require.Equal(t, uuid.Nil, notYet)
			ready(t, c)
			next, err := prepareIOSLockCommand(ctx, id)
			require.NoError(t, err)
			require.NotEqual(t, c.CommandUUID, next)
			require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE device_id=$1 AND purpose='ios:DeviceLock' AND state IN ('queued','pending','not_now')`, id))
			require.NoError(t, dispatchIOSLockCommand(ctx, next))
			c, err = lookupCommandByUUID(ctx, next.String())
			require.NoError(t, err)
		}
		// 16-result window, the revision's first-ACK evidence, and one outstanding command.
		require.LessOrEqual(t, count(t, `SELECT count(*) FROM mdm_commands WHERE device_id=$1 AND purpose='ios:DeviceLock'`, id), 18)
		require.NoError(t, nano.writer.QueryRow(ctx, `SELECT count(*) FROM commands c JOIN enrollment_queue q ON q.command_uuid=c.command_uuid WHERE q.id=$1`, id.String()).Scan(&queued))
		require.LessOrEqual(t, queued, 17)
		require.Equal(t, 1, count(t, `SELECT count(*) FROM device_operations WHERE device_id=$1 AND kind='lock'`, id))
		page := call("GET", "/devices/"+id.String()+"/operations", "", teacher)
		require.Equal(t, 200, page.Code, page.Body.String())
		require.Equal(t, 1, strings.Count(page.Body.String(), `"kind":"DeviceLock"`))
		require.Contains(t, page.Body.String(), `"evidence":"os_acknowledgement"`)
		require.NotContains(t, page.Body.String(), c.CommandUUID.String())
	})

	for _, scenario := range []string{"teacher unlock", "expiry", "replacement", "reenrollment", "removed", "inactive student"} {
		t.Run(scenario+" fences delayed dispatch and stale ACK", func(t *testing.T) {
			id := newDevice(t)
			old := lock(t, id)
			before := enqueues.Load()
			switch scenario {
			case "teacher unlock":
				require.Equal(t, 200, call("POST", "/devices/"+id.String()+"/unlock", "", teacher).Code)
			case "expiry":
				_, err = pool.Exec(ctx, `UPDATE devices SET locked_until=clock_timestamp()-interval '1 second' WHERE id=$1`, id)
			case "replacement":
				_ = lock(t, id)
				before = enqueues.Load()
				var queued int
				require.NoError(t, nano.writer.QueryRow(ctx, `SELECT count(*) FROM enrollment_queue WHERE id=$1`, id.String()).Scan(&queued))
				require.Equal(t, 1, queued, "obsolete queue heads must not delay the replacement lock")
			case "reenrollment":
				_, err = pool.Exec(ctx, `UPDATE devices SET ios_enrollment_generation=gen_random_uuid() WHERE id=$1`, id)
			case "removed":
				_, err = pool.Exec(ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, id)
			case "inactive student":
				_, err = pool.Exec(ctx, `UPDATE users SET is_active=false WHERE id=$1`, student)
				defer func() {
					_, e := pool.Exec(ctx, `UPDATE users SET is_active=true WHERE id=$1`, student)
					require.NoError(t, e)
				}()
			}
			require.NoError(t, err)
			ready(t, old)
			require.NoError(t, dispatchIOSLockCommand(ctx, old.CommandUUID))
			require.Equal(t, before, enqueues.Load())
			request, e := http.NewRequest("POST", deliveryGate.URL, strings.NewReader(fmt.Sprintf(`{"command_uuid":"%s","enrollment_id":"%s"}`, old.CommandUUID, old.EnrollmentID)))
			require.NoError(t, e)
			request.SetBasicAuth("nanomdm", nanomdmWebhookKey)
			response, e := http.DefaultClient.Do(request)
			require.NoError(t, e)
			require.NoError(t, response.Body.Close())
			require.Equal(t, http.StatusGone, response.StatusCode, "final handoff must reject stale queued work")
			// An old terminal report records history but never changes intent.
			ack(t, old, "Acknowledged")
			ready(t, old)
			next, e := prepareIOSLockCommand(ctx, id)
			require.NoError(t, e)
			if scenario == "replacement" {
				require.NotEqual(t, uuid.Nil, next)
				c, e := lookupCommandByUUID(ctx, next.String())
				require.NoError(t, e)
				require.NotEqual(t, old.DesiredRevision, c.DesiredRevision)
			} else {
				require.Equal(t, uuid.Nil, next)
			}
		})
	}

	t.Run("transient enqueue and offline push retry the same durable row", func(t *testing.T) {
		id := newDevice(t)
		failing.Store(true)
		c := lock(t, id)
		failing.Store(false)
		require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE device_id=$1`, id))
		ready(t, c)
		require.NoError(t, reconcileIOSLocks(ctx))
		// Recovery persists in NanoMDM, without a replacement UUID.
		var queued int
		require.NoError(t, nano.writer.QueryRow(ctx, `SELECT count(*) FROM enrollment_queue WHERE id=$1 AND command_uuid=$2`, id.String(), c.CommandUUID.String()).Scan(&queued))
		require.Equal(t, 1, queued)
		before := enqueues.Load()
		pushBefore := pushes.Load()
		failing.Store(true)
		ready(t, c)
		require.Error(t, dispatchIOSLockCommand(ctx, c.CommandUUID))
		failing.Store(false)
		require.Equal(t, before, enqueues.Load())
		require.Equal(t, pushBefore+1, pushes.Load())
		// Immediate repeats are suppressed by durable backoff.
		require.NoError(t, dispatchIOSLockCommand(ctx, c.CommandUUID))
		require.Equal(t, pushBefore+1, pushes.Load())
		require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE device_id=$1`, id))
		ack(t, c, "NotNow")
		require.Equal(t, c.CommandUUID, func() uuid.UUID { v, e := prepareIOSLockCommand(ctx, id); require.NoError(t, e); return v }())
		// Lost webhook: terminal NanoMDM result is recovered by dispatch.
		raw := fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict><key>Status</key><string>Acknowledged</string><key>CommandUUID</key><string>%s</string></dict></plist>`, c.CommandUUID)
		_, err = nano.writer.Exec(ctx, `UPDATE command_results SET status='Acknowledged',result=$2 WHERE command_uuid=$1`, c.CommandUUID.String(), raw)
		require.NoError(t, err)
		ready(t, c)
		require.NoError(t, dispatchIOSLockCommand(ctx, c.CommandUUID))
		current, e := lookupCommandByUUID(ctx, c.CommandUUID.String())
		require.NoError(t, e)
		require.Equal(t, CommandStateAcked, current.State)
		ready(t, current)
		next, e := prepareIOSLockCommand(ctx, id)
		require.NoError(t, e)
		require.NotEqual(t, c.CommandUUID, next)
	})

	t.Run("running worker reasserts after a real ACK without dashboard polling", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		ack(t, c, "Acknowledged")
		var acknowledged time.Time
		require.NoError(t, pool.QueryRow(ctx, `SELECT completed_at FROM mdm_commands WHERE command_uuid=$1`, c.CommandUUID).Scan(&acknowledged))
		workerContext, stop := context.WithCancel(ctx)
		done := startIOSLockEnforcement(workerContext)
		defer func() {
			stop()
			select {
			case <-done:
			case <-time.After(6 * time.Second):
				t.Error("lock worker did not stop")
			}
		}()
		require.Eventually(t, func() bool {
			var n int
			return nano.writer.QueryRow(ctx, `SELECT count(*) FROM enrollment_queue WHERE id=$1`, id.String()).Scan(&n) == nil && n == 2
		}, 15*time.Second, 100*time.Millisecond)
		var next uuid.UUID
		var prepared time.Time
		require.NoError(t, pool.QueryRow(ctx, `SELECT command_uuid,created_at FROM mdm_commands WHERE device_id=$1 AND purpose='ios:DeviceLock' ORDER BY created_at DESC LIMIT 1`, id).Scan(&next, &prepared))
		require.NotEqual(t, c.CommandUUID, next)
		require.GreaterOrEqual(t, prepared.Sub(acknowledged), iosLockReassertDelay)
	})

	t.Run("device errors back off but do not abandon desired state", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		ack(t, c, "Error")
		next, e := prepareIOSLockCommand(ctx, id)
		require.NoError(t, e)
		require.Equal(t, uuid.Nil, next)
		_, err = pool.Exec(ctx, `UPDATE mdm_commands SET completed_at=clock_timestamp()-interval '6 minutes' WHERE command_uuid=$1`, c.CommandUUID)
		require.NoError(t, err)
		next, e = prepareIOSLockCommand(ctx, id)
		require.NoError(t, e)
		require.NotEqual(t, c.CommandUUID, next)
	})

	t.Run("competing workers prepare and dispatch only one new command", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		ack(t, c, "Acknowledged")
		ready(t, c)
		var group sync.WaitGroup
		ids := make(chan uuid.UUID, 8)
		errs := make(chan error, 8)
		for range 8 {
			group.Add(1)
			go func() { defer group.Done(); id, e := prepareIOSLockCommand(ctx, id); ids <- id; errs <- e }()
		}
		group.Wait()
		close(ids)
		close(errs)
		for e := range errs {
			require.NoError(t, e)
		}
		var next uuid.UUID
		for id := range ids {
			if next == uuid.Nil {
				next = id
			}
			require.Equal(t, next, id)
		}
		before := enqueues.Load()
		errs = make(chan error, 8)
		for range 8 {
			group.Add(1)
			go func() { defer group.Done(); errs <- dispatchIOSLockCommand(ctx, next) }()
		}
		group.Wait()
		close(errs)
		for e := range errs {
			require.NoError(t, e)
		}
		require.Equal(t, before+1, enqueues.Load())
	})

	t.Run("separate accepting process exits and reconciliation recovers its lock", func(t *testing.T) {
		id := newDevice(t)
		executable, e := os.Executable()
		require.NoError(t, e)
		receipt := filepath.Join(t.TempDir(), "accepted-lock")
		child := exec.CommandContext(ctx, executable, "-test.run=^TestDeviceOperationAcceptanceProcess$", "-test.timeout=30s")
		dsn := os.Getenv("VIDI_DEVICE_OPERATIONS_PROBE")
		child.Env = append(os.Environ(), "VIDI_OPERATION_CHILD_DSN="+dsn, "VIDI_OPERATION_CHILD_TEACHER="+teacher.String(), "VIDI_OPERATION_CHILD_DEVICE="+id.String(), "VIDI_OPERATION_CHILD_KEY="+uuid.NewString(), "VIDI_OPERATION_CHILD_RECEIPT="+receipt, "VIDI_OPERATION_CHILD_ACTION=lock")
		before := enqueues.Load()
		output, e := child.CombinedOutput()
		require.NoError(t, e, string(output))
		require.Equal(t, before, enqueues.Load())
		operation, e := os.ReadFile(receipt)
		require.NoError(t, e)
		var command string
		require.NoError(t, pool.QueryRow(ctx, `SELECT c.command_uuid::text FROM device_operation_commands x JOIN mdm_commands c ON c.command_uuid=x.command_uuid WHERE x.operation_id=$1`, string(operation)).Scan(&command))
		c, e := lookupCommandByUUID(ctx, command)
		require.NoError(t, e)
		reopened, e := pgxpool.New(ctx, dsn)
		require.NoError(t, e)
		defer reopened.Close()
		prior := db.Pool
		db.Pool = &db.ScopedPool{Pool: reopened}
		defer func() { db.Pool = prior }()
		ready(t, c)
		require.NoError(t, reconcileIOSLocks(ctx))
		recovered, e := prepareIOSLockCommand(ctx, id)
		require.NoError(t, e)
		require.Equal(t, c.CommandUUID, recovered)
		var queued int
		require.NoError(t, nano.writer.QueryRow(ctx, `SELECT count(*) FROM enrollment_queue WHERE id=$1 AND command_uuid=$2`, id.String(), command).Scan(&queued))
		require.Equal(t, 1, queued)
		require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE device_id=$1`, id))
	})

	t.Run("durable desired state recovers missing work after restart", func(t *testing.T) {
		id := newDevice(t)
		// Simulate a desired-state writer/previous process with no command or
		// callback in memory. The device-operation trigger records the epoch.
		_, err = pool.Exec(ctx, `UPDATE devices SET locked_until=now()+interval '1 hour',lock_revision=lock_revision+1 WHERE id=$1`, id)
		require.NoError(t, err)
		require.NoError(t, reconcileIOSLocks(ctx))
		require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE device_id=$1 AND purpose='ios:DeviceLock'`, id))
		_, err = pool.Exec(ctx, `UPDATE devices SET platform='android' WHERE id=$1`, id)
		require.NoError(t, err)
		next, e := prepareIOSLockCommand(ctx, id)
		require.NoError(t, e)
		require.Equal(t, uuid.Nil, next)
	})

	t.Run("delivery transaction serializes unlock through HTTP handoff", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		oldKey := nanomdmWebhookKey
		nanomdmWebhookKey = "secure-lock-fixture"
		defer func() { nanomdmWebhookKey = oldKey }()
		gate := httptest.NewServer(http.HandlerFunc(HandleIOSLockDelivery))
		defer gate.Close()
		request, _ := http.NewRequest("POST", gate.URL, strings.NewReader(fmt.Sprintf(`{"command_uuid":"%s","enrollment_id":"%s"}`, c.CommandUUID, id)))
		request.SetBasicAuth("nanomdm", nanomdmWebhookKey)
		response, e := http.DefaultClient.Do(request)
		require.NoError(t, e)
		require.Equal(t, 200, response.StatusCode)
		var permit struct {
			ValidForMS *int64 `json:"valid_for_ms"`
		}
		require.NoError(t, json.NewDecoder(response.Body).Decode(&permit))
		require.NotNil(t, permit.ValidForMS, "permit must be relative to the database clock")
		require.Greater(t, *permit.ValidForMS, int64(1000))
		require.LessOrEqual(t, *permit.ValidForMS, int64(8000))
		finished := make(chan error, 1)
		go func() {
			_, e := pool.Exec(ctx, `UPDATE devices SET locked_until=NULL,lock_revision=lock_revision+1 WHERE id=$1`, id)
			finished <- e
		}()
		select {
		case e := <-finished:
			t.Fatalf("unlock committed during handoff: %v", e)
		case <-time.After(100 * time.Millisecond):
		}
		require.NoError(t, response.Body.Close())
		select {
		case e := <-finished:
			require.NoError(t, e)
		case <-time.After(2 * time.Second):
			t.Fatal("unlock did not resume after handoff")
		}
		request, _ = http.NewRequest("POST", gate.URL, strings.NewReader(fmt.Sprintf(`{"command_uuid":"%s","enrollment_id":"%s"}`, c.CommandUUID, id)))
		request.SetBasicAuth("nanomdm", nanomdmWebhookKey)
		response, e = http.DefaultClient.Do(request)
		require.NoError(t, e)
		defer func() { _ = response.Body.Close() }()
		require.Equal(t, http.StatusGone, response.StatusCode)
	})

	t.Run("stale queue cleanup cancels old commands without resurrecting intent", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		require.Equal(t, 200, call("POST", "/devices/"+id.String()+"/unlock", "", teacher).Code)
		ready(t, c)
		require.NoError(t, retireStaleIOSLocks(ctx))
		var queued int
		require.NoError(t, nano.writer.QueryRow(ctx, `SELECT count(*) FROM enrollment_queue WHERE id=$1`, id.String()).Scan(&queued))
		require.Zero(t, queued)
		current, e := lookupCommandByUUID(ctx, c.CommandUUID.String())
		require.NoError(t, e)
		require.Equal(t, CommandStateFailed, current.State)
		require.NoError(t, completeCommand(ctx, c, "Acknowledged", ""))
		next, e := prepareIOSLockCommand(ctx, id)
		require.NoError(t, e)
		require.Equal(t, uuid.Nil, next)
	})

	t.Run("retired locks are cancellations not pipeline incidents", func(t *testing.T) {
		retired := newDevice(t)
		c := lock(t, retired)
		require.Equal(t, 200, call("POST", "/devices/"+retired.String()+"/unlock", "", teacher).Code)
		ready(t, c)
		require.NoError(t, retireStaleIOSLocks(ctx))
		current, e := lookupCommandByUUID(ctx, c.CommandUUID.String())
		require.NoError(t, e)
		require.Equal(t, CommandStateFailed, current.State)
		// Positive control: a real device error remains incident evidence.
		broken := newDevice(t)
		ack(t, lock(t, broken), "Error")
		require.NoError(t, ReconcileSystemIncidents(ctx))
		member := func(device uuid.UUID) int {
			return count(t, `SELECT count(*) FROM incident_affected a JOIN incidents i ON i.id=a.incident_id
 WHERE a.device_id=$1 AND a.recovered_at IS NULL AND i.type='mdm_pipeline_failure' AND i.details->>'request_type'='DeviceLock'`, device)
		}
		require.Equal(t, 1, member(broken))
		require.Zero(t, member(retired))
	})

	t.Run("history trim keeps acknowledgement evidence for every retained revision", func(t *testing.T) {
		id := newDevice(t)
		first := lock(t, id)
		ack(t, first, "Acknowledged")
		repeat := func(c mdmCommandRow, n int) mdmCommandRow {
			for range n {
				ready(t, c)
				next, e := prepareIOSLockCommand(ctx, id)
				require.NoError(t, e)
				require.NotEqual(t, uuid.Nil, next)
				c, e = lookupCommandByUUID(ctx, next.String())
				require.NoError(t, e)
				ack(t, c, "Acknowledged")
			}
			return c
		}
		repeat(first, 3)
		second := lock(t, id)
		ack(t, second, "Acknowledged")
		repeat(second, 20)
		// The first acknowledgement of each revision is the stable public child.
		for _, c := range []mdmCommandRow{first, second} {
			require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE command_uuid=$1 AND state='acknowledged'`, c.CommandUUID), "revision %d lost its evidence", c.DesiredRevision)
		}
		// 16-result window plus one evidence row per retained revision and the newest attempt.
		require.LessOrEqual(t, count(t, `SELECT count(*) FROM mdm_commands WHERE device_id=$1 AND purpose='ios:DeviceLock'`, id), 19)
		page := call("GET", "/devices/"+id.String()+"/operations", "", teacher)
		require.Equal(t, 200, page.Code, page.Body.String())
		// Both the superseded and the current lock keep their device ACK child.
		require.Equal(t, 2, strings.Count(page.Body.String(), `{"kind":"DeviceLock","state":"responded_without_verification","evidence":"os_acknowledgement"}`), page.Body.String())
	})

	t.Run("repeat acknowledgements do not renotify the operation", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		version := func() int {
			return count(t, `SELECT version FROM device_operations WHERE device_id=$1 AND kind='lock' AND lock_revision=$2`, id, c.DesiredRevision)
		}
		ack(t, c, "Acknowledged")
		ready(t, c)
		settled := version()
		for range 3 {
			next, e := prepareIOSLockCommand(ctx, id)
			require.NoError(t, e)
			require.NoError(t, dispatchIOSLockCommand(ctx, next))
			c, e = lookupCommandByUUID(ctx, next.String())
			require.NoError(t, e)
			ack(t, c, "Acknowledged")
			ready(t, c)
		}
		require.Equal(t, settled, version())
	})

	t.Run("unrevisioned legacy DeviceLock is retired in both stores", func(t *testing.T) {
		id := newDevice(t)
		legacy := uuid.New()
		body := string(replaceCommandUUID(DeviceLockCommandPlist("", ""), legacy.String()))
		_, err = pool.Exec(ctx, `INSERT INTO mdm_commands(id,device_id,enrollment_id,command_uuid,request_type,purpose,plist,state)
 VALUES(gen_random_uuid(),$1,$2,$3,'DeviceLock','ios:DeviceLock',$4,'pending')`, id, id.String(), legacy, body)
		require.NoError(t, err)
		_, err = nano.writer.Exec(ctx, `INSERT INTO commands(command_uuid,request_type,command) VALUES($1,'DeviceLock',$2)`, legacy.String(), body)
		require.NoError(t, err)
		_, err = nano.writer.Exec(ctx, `INSERT INTO enrollment_queue(id,command_uuid) VALUES($1,$2)`, id.String(), legacy.String())
		require.NoError(t, err)
		// Final handoff discovers it first: queue head and Core row both end.
		request, _ := http.NewRequest("POST", deliveryGate.URL, strings.NewReader(fmt.Sprintf(`{"command_uuid":"%s","enrollment_id":"%s"}`, legacy, id)))
		request.SetBasicAuth("nanomdm", nanomdmWebhookKey)
		response, e := http.DefaultClient.Do(request)
		require.NoError(t, e)
		require.NoError(t, response.Body.Close())
		require.Equal(t, http.StatusGone, response.StatusCode)
		var queued int
		require.NoError(t, nano.writer.QueryRow(ctx, `SELECT count(*) FROM enrollment_queue WHERE id=$1`, id.String()).Scan(&queued))
		require.Zero(t, queued)
		require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE command_uuid=$1 AND state='failed' AND error_message=$2`, legacy, iosLockIntentEnded))
		// Background retirement also covers rows that never reach a check-in.
		other := uuid.New()
		_, err = pool.Exec(ctx, `INSERT INTO mdm_commands(id,device_id,enrollment_id,command_uuid,request_type,purpose,plist,state)
 VALUES(gen_random_uuid(),$1,$2,$3,'DeviceLock','ios:DeviceLock','legacy','pending')`, id, id.String(), other)
		require.NoError(t, err)
		require.NoError(t, retireStaleIOSLocks(ctx))
		require.Equal(t, 1, count(t, `SELECT count(*) FROM mdm_commands WHERE command_uuid=$1 AND state='failed'`, other))
	})

	t.Run("stale handoff fails visibly when cancellation is unavailable", func(t *testing.T) {
		id := newDevice(t)
		c := lock(t, id)
		require.Equal(t, 200, call("POST", "/devices/"+id.String()+"/unlock", "", teacher).Code)
		prior := db.NanoMDMPool
		db.NanoMDMPool = nil
		request, _ := http.NewRequest("POST", deliveryGate.URL, strings.NewReader(fmt.Sprintf(`{"command_uuid":"%s","enrollment_id":"%s"}`, c.CommandUUID, id)))
		request.SetBasicAuth("nanomdm", nanomdmWebhookKey)
		response, e := http.DefaultClient.Do(request)
		db.NanoMDMPool = prior
		require.NoError(t, e)
		require.NoError(t, response.Body.Close())
		require.Equal(t, http.StatusServiceUnavailable, response.StatusCode)
	})
}
