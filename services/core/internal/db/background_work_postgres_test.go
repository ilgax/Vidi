//go:build integration

package db

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestBackgroundWorkMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	schema := "background_work_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	config, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	previous := Pool
	Pool = pool
	t.Cleanup(func() {
		Pool = previous
		pool.Close()
		_, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
		admin.Close()
	})
	// Model the preceding installation's ledger. Its immutable numbered steps
	// and named feature migrations must not be renumbered or applied again.
	_, err = pool.Exec(ctx, `CREATE TABLE publish_schema_migrations(name text PRIMARY KEY,applied_at timestamptz DEFAULT now());
CREATE TABLE repair_jobs(id uuid PRIMARY KEY,status text NOT NULL,updated_at timestamptz NOT NULL);
INSERT INTO repair_jobs VALUES(gen_random_uuid(),'repairing',now()-interval '10 minutes'),(gen_random_uuid(),'repaired',now());`)
	require.NoError(t, err)
	for i := 0; i < len(schemaMigrations)-1; i++ {
		_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES($1)", fmt.Sprintf("%03d_ios_mdm", i+1))
		require.NoError(t, err)
	}
	for _, name := range []string{"alerts_v2_20260908", "alerts_v2_review_20260908", "ios_app_compliance_20260908", "ios_compliance_observation_time_20260909", "android_vpn_resilience_20260909", "native_companion_retirement_20260909", "android_app_access_20260910", "student_transfer_history_20260911", "device_blackbox_20260915", "relay_sensitive_commands_20260916", "ios_app_remediation_20260916", "ios_profile_integrity_20260916", "android_dns_retry_20260919", "device_operations_20260922", "ios_secure_lock_20261001", "device_app_history_20261002"} {
		_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES($1)", name)
		require.NoError(t, err)
	}
	var workers sync.WaitGroup
	errors := make(chan error, 4)
	for n := 0; n < 4; n++ {
		workers.Add(1)
		go func() { defer workers.Done(); errors <- MigrateSchema(ctx) }()
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	var definition string
	require.NoError(t, pool.QueryRow(ctx, `SELECT pg_get_indexdef(indexrelid) FROM pg_index WHERE indexrelid='idx_repair_jobs_pending_updated'::regclass AND indisvalid`).Scan(&definition))
	require.Contains(t, definition, "(updated_at)")
	require.Contains(t, definition, "status = 'repairing'")
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM repair_jobs").Scan(&count))
	require.Equal(t, 2, count)
	require.NoError(t, MigrateSchema(ctx))
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM publish_schema_migrations").Scan(&count))
	require.Equal(t, len(schemaMigrations)+18, count)
}
