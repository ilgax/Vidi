//go:build integration

package api

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestSecureLockOverridePostgresAuditEnrollmentAndIdempotence(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is required")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer admin.Close()
	schema := "local_override_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()
	// The deployment schema is checked by Admin's real Alembic migration suite.
	_, err = pool.Exec(ctx, `CREATE TABLE devices (
        id uuid PRIMARY KEY,media_enrollment_generation uuid NOT NULL,removed_at timestamptz,
        lock_revision bigint NOT NULL,locked_until timestamptz);
        CREATE TABLE secure_lock_override_events (
        device_id uuid,enrollment_generation uuid,client_event_id uuid,
        lock_revision bigint,credential_reference uuid,authorization_version bigint,
        occurred_at timestamptz,PRIMARY KEY(device_id,enrollment_generation,client_event_id));`)
	require.NoError(t, err)
	ctx = withDBPool(ctx, pool)
	device, enrollment := uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO devices VALUES($1,$2,NULL,84,'9999-12-31')`, device, enrollment)
	require.NoError(t, err)
	event := LocalLockOverrideEvent{uuid.New(), enrollment, 84, uuid.New(), 5, time.Now().UTC()}
	for i := 0; i < 2; i++ {
		require.Equal(t, []uuid.UUID{event.ClientEventID}, persistLocalLockOverrides(ctx, device, []LocalLockOverrideEvent{event}))
	}
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM secure_lock_override_events`).Scan(&count))
	require.Equal(t, 1, count)
	// Upload never updates authoritative teacher lock state.
	var revision int64
	var active bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT lock_revision,locked_until IS NOT NULL FROM devices`).Scan(&revision, &active))
	require.Equal(t, int64(84), revision)
	require.True(t, active)
	_, err = pool.Exec(ctx, `UPDATE devices SET media_enrollment_generation=$1`, uuid.New())
	require.NoError(t, err)
	require.Empty(t, persistLocalLockOverrides(ctx, device, []LocalLockOverrideEvent{event}))
	event.EnrollmentGeneration = enrollment
	_, err = pool.Exec(ctx, `UPDATE devices SET media_enrollment_generation=$1,removed_at=now()`, enrollment)
	require.NoError(t, err)
	require.Empty(t, persistLocalLockOverrides(ctx, device, []LocalLockOverrideEvent{event}))
	event.LockRevision = -1
	require.Empty(t, persistLocalLockOverrides(ctx, device, []LocalLockOverrideEvent{event}))
}
