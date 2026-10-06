//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOwnershipGateSerializesAgainstTransferAndReusesConnection(t *testing.T) {
	f := newIncidentFixture(t)
	scoped := &db.ScopedPool{Pool: f.pool}
	ctx := withDBPool(context.Background(), scoped)
	leased, release, err := acquireTeacherOwnership(ctx, f.teacher)
	require.NoError(t, err)
	defer release()
	tx, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	timeout, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, err = tx.Exec(timeout, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "vidi-teacher-ownership:"+f.teacher.String())
	require.Error(t, err, "Transfer cannot commit while teacher is using old ownership")
	// A handler can commit its own transaction without relinquishing the gate.
	handler, err := scoped.Begin(leased)
	require.NoError(t, err)
	require.NoError(t, handler.Commit(leased))
	var pid1, pid2 int
	require.NoError(t, scoped.QueryRow(leased, "SELECT pg_backend_pid()").Scan(&pid1))
	require.NoError(t, scoped.QueryRow(leased, "SELECT pg_backend_pid()").Scan(&pid2))
	require.Equal(t, pid1, pid2)
}

func TestQueuedWebsocketPayloadRechecksTransferredOwnership(t *testing.T) {
	f := newIncidentFixture(t)
	message := MustMarshal(map[string]any{"type": "dns_log", "data": map[string]any{"device_id": f.device}})
	require.True(t, websocketMessageOwned(f.ctx, f.teacher, message))
	_, err := f.pool.Exec(f.ctx, "UPDATE users SET created_by=$1 WHERE id=$2", f.other, f.student)
	require.NoError(t, err)
	require.False(t, websocketMessageOwned(f.ctx, f.teacher, message))
	require.True(t, websocketMessageOwned(f.ctx, f.other, message))
	require.True(t, websocketMessageOwned(f.ctx, f.dev, message))
	_, err = f.pool.Exec(f.ctx, "UPDATE users SET is_active=false WHERE id=$1", f.other)
	require.NoError(t, err)
	require.False(t, websocketMessageOwned(f.ctx, f.other, message))
}

func TestTeacherDeviceListEnrichesIOSWithOwnershipLease(t *testing.T) {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices
 ADD model text, ADD last_checkin timestamptz, ADD last_dns_at timestamptz,
 ADD last_ip text, ADD last_asn text, ADD last_ip_type text,
 ADD grace_period_mins int DEFAULT 20,
 ADD push_token text, ADD locked_until timestamptz, ADD lock_message text, ADD lock_image_url text,
 ADD lock_revision bigint DEFAULT 0, ADD enrolled_at timestamptz DEFAULT now(),
 ADD integrity_state text, ADD integrity_verdict_json jsonb, ADD integrity_last_attempted_at timestamptz,
 ADD integrity_last_success_at timestamptz, ADD integrity_last_error_category text,
 ADD integrity_last_error_message text, ADD dns_monitoring_resumed_at timestamptz,
 ADD last_private_relay_attempt_at timestamptz, ADD update_restricted_version_code bigint;
 CREATE TABLE mdm_inventory(device_id uuid PRIMARY KEY,payload jsonb,captured_at timestamptz);
 UPDATE devices SET platform='ios',udid=id::text;
 INSERT INTO mdm_inventory SELECT id,'{"OSVersion":"18.0","BatteryLevel":0.9}',now() FROM devices;`)
	require.NoError(t, err)
	scoped := &db.ScopedPool{Pool: f.pool}
	previous := db.Pool
	db.Pool = scoped
	t.Cleanup(func() { db.Pool = previous })
	ctx, release, err := acquireTeacherOwnership(withDBPool(f.ctx, scoped), f.teacher)
	require.NoError(t, err)
	defer release()
	ctx = context.WithValue(ctx, ctxTeacherKey{}, teacherCtx{ID: f.teacher, Role: "teacher"})
	response := httptest.NewRecorder()
	HandleTeacherListDevices(response, httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil).WithContext(ctx))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct{ Data []deviceResponse }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Data, 1, "The ownership lease must still exclude another teacher's device")
	require.Equal(t, f.device.String(), body.Data[0].ID)
	require.NotNil(t, body.Data[0].IOS)
	require.Equal(t, "success", body.Data[0].IOS.InventoryState)
	require.NotNil(t, body.Data[0].IOS.InventoryTimestamp)
	require.Equal(t, "18.0", *body.Data[0].IOS.OsVersion)
	require.InDelta(t, 0.9, *body.Data[0].IOS.BatteryLevel, 0.000001)
}

func TestTransferredAccessIncidentsCommitWithReceiptAndRetry(t *testing.T) {
	f := newAccessFixture(t)
	request, _, err := createAccess(f.ctx, f.device, accessInput())
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `CREATE TABLE student_transfers(id uuid PRIMARY KEY,student_id uuid,source_id uuid,destination_id uuid,created_at timestamptz DEFAULT now(),reconciled_at timestamptz);
 CREATE FUNCTION reject_transfer_receipt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'receipt unavailable'; END $$;
 CREATE TRIGGER reject_transfer_receipt BEFORE UPDATE ON student_transfers FOR EACH ROW EXECUTE FUNCTION reject_transfer_receipt();`)
	require.NoError(t, err)
	// Model the committed Admin cancellation and receipt; cross-service transfer
	// acceptance separately executes the actual Admin transaction before Core.
	_, err = f.pool.Exec(f.ctx, `UPDATE app_access_requests SET responsible_teacher_id=$1,status='cancelled',resolved_at=now() WHERE id=$2`, f.other, request)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE users SET created_by=$1 WHERE id=$2`, f.other, f.student)
	require.NoError(t, err)
	receipt := uuid.New()
	_, err = f.pool.Exec(f.ctx, `INSERT INTO student_transfers(id,student_id,source_id,destination_id) VALUES($1,$2,$3,$4)`, receipt, f.student, f.teacher, f.other)
	require.NoError(t, err)
	require.ErrorContains(t, ReconcileStudentTransfers(f.ctx), "receipt unavailable")
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM student_transfers WHERE reconciled_at IS NULL`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE type='app_access_request' AND resolved_at IS NULL AND requires_attention`))
	require.Zero(t, f.count(t, `SELECT count(*) FROM incident_events WHERE kind='resolved'`), "Incident resolution must roll back with the receipt")
	_, err = f.pool.Exec(f.ctx, `DROP TRIGGER reject_transfer_receipt ON student_transfers`)
	require.NoError(t, err)
	require.NoError(t, ReconcileStudentTransfers(f.ctx))
	require.NoError(t, ReconcileStudentTransfers(f.ctx))
	require.Zero(t, f.count(t, `SELECT count(*) FROM student_transfers WHERE reconciled_at IS NULL`))
	require.Zero(t, f.count(t, `SELECT count(*) FROM incidents WHERE type='app_access_request' AND resolved_at IS NULL`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incident_events WHERE kind='resolved'`), "Retry must not duplicate lifecycle events")
}

func TestTransferredAccessIncidentsSurviveSuccessiveTransfers(t *testing.T) {
	f := newAccessFixture(t)
	old, _, err := createAccess(f.ctx, f.device, accessInput())
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `CREATE TABLE student_transfers(id uuid PRIMARY KEY,student_id uuid,source_id uuid,destination_id uuid,created_at timestamptz DEFAULT now(),reconciled_at timestamptz)`)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE app_access_requests SET status='cancelled',resolved_at=now(),created_at=now()-interval '11 seconds' WHERE id=$1`, old)
	require.NoError(t, err)
	// A -> B -> A committed before either receipt is consumed. The cancelled
	// request belongs to the current owner again but must still be resolved.
	for _, owners := range [][2]uuid.UUID{{f.teacher, f.other}, {f.other, f.teacher}} {
		_, err = f.pool.Exec(f.ctx, `INSERT INTO student_transfers(id,student_id,source_id,destination_id) VALUES($1,$2,$3,$4)`, uuid.New(), f.student, owners[0], owners[1])
		require.NoError(t, err)
	}
	fresh, created, err := createAccess(f.ctx, f.device, accessInput())
	require.NoError(t, err)
	require.True(t, created)
	require.NotEqual(t, old, fresh)
	// A concurrent device mutation owns the row first; failed admission leaves
	// the receipt pending and no partial incident changes behind.
	transaction, err := f.pool.Begin(f.ctx)
	require.NoError(t, err)
	defer func() { _ = transaction.Rollback(f.ctx) }()
	_, err = transaction.Exec(f.ctx, `SELECT id FROM devices WHERE id=$1 FOR UPDATE`, f.device)
	require.NoError(t, err)
	deadline, cancel := context.WithTimeout(f.ctx, 100*time.Millisecond)
	require.Error(t, ReconcileStudentTransfers(deadline))
	cancel()
	require.NoError(t, transaction.Rollback(f.ctx))
	require.Equal(t, 2, f.count(t, `SELECT count(*) FROM student_transfers WHERE reconciled_at IS NULL`))
	require.NoError(t, ReconcileStudentTransfers(f.ctx))
	require.NoError(t, ReconcileStudentTransfers(f.ctx))
	require.Zero(t, f.count(t, `SELECT count(*) FROM student_transfers WHERE reconciled_at IS NULL`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents i JOIN app_access_requests r ON r.incident_id=i.id WHERE r.status='cancelled' AND i.resolved_at IS NOT NULL`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents i JOIN app_access_requests r ON r.incident_id=i.id WHERE r.status='pending' AND i.resolved_at IS NULL AND i.requires_attention`), "Do not close a new owner's pending request")
}
