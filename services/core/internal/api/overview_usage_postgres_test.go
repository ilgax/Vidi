//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func overviewUsageFixture(t *testing.T) incidentFixture {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices ADD push_token text;
 CREATE TABLE screen_time_requests (
 id uuid PRIMARY KEY, device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 requested_by uuid NOT NULL, status text NOT NULL, requested_at timestamptz NOT NULL,
 expires_at timestamptz NOT NULL, range_start timestamptz NOT NULL, range_end timestamptz NOT NULL,
 captured_at timestamptz, completed_at timestamptz, total_foreground_ms bigint, failure_code text);
 CREATE UNIQUE INDEX pending_usage ON screen_time_requests(device_id) WHERE status = 'pending';`)
	require.NoError(t, err)
	return f
}

func TestOverviewUsagePostgresEligibilityAndFreshness(t *testing.T) {
	f := overviewUsageFixture(t)
	now := time.Now().UTC()
	for _, tc := range []struct {
		name        string
		mutate      string
		snapshotAge time.Duration
		want        bool
	}{
		{name: "missing Android", want: true},
		{name: "fresh Android", snapshotAge: time.Minute},
		{name: "stale Android", snapshotAge: 6 * time.Minute, want: true},
		{name: "iOS", mutate: "UPDATE devices SET platform='ios' WHERE id=$1"},
		{name: "removed", mutate: "UPDATE devices SET removed_at=now() WHERE id=$1"},
		{name: "deleted", mutate: "DELETE FROM devices WHERE id=$1"},
		{name: "unassigned", mutate: "UPDATE devices SET student_id=NULL WHERE id=$1"},
		{name: "other teacher", mutate: "UPDATE devices SET student_id=(SELECT id FROM users WHERE created_by <> (SELECT created_by FROM users WHERE id=(SELECT student_id FROM devices WHERE id=$1)) AND role='student' LIMIT 1) WHERE id=$1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			device := uuid.New()
			_, err := f.pool.Exec(f.ctx, "INSERT INTO devices(id,student_id) VALUES($1,$2)", device, f.student)
			require.NoError(t, err)
			if tc.mutate != "" {
				_, err = f.pool.Exec(f.ctx, tc.mutate, device)
				require.NoError(t, err)
			}
			if tc.snapshotAge > 0 {
				captured := now.Add(-tc.snapshotAge)
				// A legitimate zero report is usable. Recent arrival cannot freshen stale capture.
				_, err = f.pool.Exec(f.ctx, `INSERT INTO screen_time_requests
     (id,device_id,requested_by,status,requested_at,expires_at,range_start,range_end,captured_at,completed_at,total_foreground_ms)
     VALUES($1,$2,$3,'completed',$4,$5,$4,$4,$4,$5,0)`, uuid.New(), device, f.teacher, captured, now)
				require.NoError(t, err)
			}
			delivery, pending, err := prepareOverviewUsageRefresh(f.ctx, f.teacher, device, now)
			require.NoError(t, err)
			require.Equal(t, tc.want, delivery != nil)
			require.Equal(t, tc.want, pending)
		})
	}
	_, err := f.pool.Exec(f.ctx, "UPDATE users SET is_active=false WHERE id=$1", f.student)
	require.NoError(t, err)
	delivery, pending, err := prepareOverviewUsageRefresh(f.ctx, f.teacher, f.device, now)
	require.NoError(t, err)
	require.Nil(t, delivery)
	require.False(t, pending)
	// The listing itself is teacher scoped and filters disabled students, including for dev callers.
	rows, err := f.pool.Query(f.ctx, "SELECT d.id"+overviewUsageDevices, f.teacher)
	require.NoError(t, err)
	defer rows.Close()
	require.False(t, rows.Next())
}

func TestOverviewUsagePostgresConcurrentRequestsAndPermissionFailureThrottle(t *testing.T) {
	f := overviewUsageFixture(t)
	now := time.Now().UTC()
	var created atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			delivery, pending, err := prepareOverviewUsageRefresh(f.ctx, f.teacher, f.device, now)
			if err != nil {
				t.Error(err)
				return
			}
			if !pending {
				t.Error("expected pending request")
			}
			if delivery != nil {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, created.Load())
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM screen_time_requests"))
	_, err := f.pool.Exec(f.ctx, "UPDATE screen_time_requests SET status='permission_denied'")
	require.NoError(t, err)
	delivery, pending, err := prepareOverviewUsageRefresh(f.ctx, f.teacher, f.device, now.Add(time.Minute))
	require.NoError(t, err)
	require.Nil(t, delivery)
	require.False(t, pending)
	delivery, pending, err = prepareOverviewUsageRefresh(f.ctx, f.teacher, f.device, now.Add(6*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, delivery)
	require.True(t, pending)
	// Offline pending work eventually expires and can be requested again.
	delivery, pending, err = prepareOverviewUsageRefresh(f.ctx, f.teacher, f.device, now.Add(17*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, delivery)
	require.True(t, pending)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM screen_time_requests WHERE status='expired'"))
}

func TestOverviewUsagePostgresEndpointIsolatesFailures(t *testing.T) {
	f := overviewUsageFixture(t)
	second := uuid.New()
	_, err := f.pool.Exec(f.ctx, "INSERT INTO devices(id,student_id) VALUES($1,$2)", second, f.student)
	require.NoError(t, err)
	// Fail persistence for one device, preserving the other device's transaction.
	_, err = f.pool.Exec(f.ctx, "ALTER TABLE screen_time_requests ADD CHECK(device_id <> '"+f.device.String()+"'::uuid)")
	require.NoError(t, err)
	req := withTeacher(httptest.NewRequest("POST", "/api/teacher/overview/usage-refresh", nil).WithContext(f.ctx), teacherCtx{ID: f.teacher, Role: "teacher"})
	response := httptest.NewRecorder()
	HandleTeacherRefreshOverviewUsage(response, req)
	require.Equal(t, 202, response.Code)
	var result struct {
		Data struct{ Requested, Pending, Failed int }
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Equal(t, 1, result.Data.Requested)
	require.Equal(t, 1, result.Data.Pending)
	require.Equal(t, 1, result.Data.Failed)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM screen_time_requests WHERE device_id=$1", second))
	require.Zero(t, f.count(t, "SELECT count(*) FROM screen_time_requests WHERE device_id=$1", f.otherDevice))
}

func TestOverviewUsagePostgresResponseDoesNotWaitForFCM(t *testing.T) {
	f := overviewUsageFixture(t)
	_, err := f.pool.Exec(f.ctx, "UPDATE devices SET push_token='test-token' WHERE id=$1", f.device)
	require.NoError(t, err)
	oldReady, oldSend := firebaseCommandReady, sendScreenTimeRequestCommand
	started, release, sent := make(chan struct{}), make(chan struct{}), make(chan struct{})
	firebaseCommandReady = func() bool { return true }
	sendScreenTimeRequestCommand = func(ctx context.Context, _ string, _ screenTimeRequestState) error {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		close(sent)
		return nil
	}
	defer func() {
		close(release)
		select {
		case <-sent:
		case <-time.After(2 * time.Second):
			t.Error("push worker did not finish")
		}
		firebaseCommandReady, sendScreenTimeRequestCommand = oldReady, oldSend
	}()
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := withTeacher(httptest.NewRequest("POST", "/", nil).WithContext(f.ctx), teacherCtx{ID: f.teacher, Role: "teacher"})
		HandleTeacherRefreshOverviewUsage(response, req)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh response waited for FCM")
	}
	require.Equal(t, 202, response.Code)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("push was not dispatched")
	}
	// A second Overview opening must report the same pending work without re-sending.
	delivery, pending, err := prepareOverviewUsageRefresh(f.ctx, f.teacher, f.device, time.Now().UTC())
	require.NoError(t, err)
	require.Nil(t, delivery)
	require.True(t, pending)
}
