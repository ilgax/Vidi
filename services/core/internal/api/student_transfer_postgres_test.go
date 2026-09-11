//go:build integration

package api

import (
	"context"
	"core/internal/db"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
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
	defer tx.Rollback(ctx)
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
