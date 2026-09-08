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

// Exercise the real ledger/advisory lock on a pre-feature schema, including
// an Admin-created nullable epoch. This test does not claim to run TimescaleDB.
func TestIOSComplianceMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	schema := "compliance_migration_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	previous := Pool
	Pool = pool
	t.Cleanup(func() {
		Pool = previous
		pool.Close()
		_, e := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		if e != nil {
			t.Error(e)
		}
		admin.Close()
	})
	_, err = pool.Exec(ctx, `CREATE TABLE devices(id uuid PRIMARY KEY,platform text,removed_at timestamptz,app_block_policy_revision bigint,management_ready_at timestamptz,last_management_checkin timestamptz,ios_enrollment_generation uuid);
 CREATE TABLE incidents(id uuid PRIMARY KEY);
 CREATE TABLE publish_schema_migrations(name text PRIMARY KEY,applied_at timestamptz NOT NULL DEFAULT now());
 INSERT INTO devices(id,platform) VALUES(gen_random_uuid(),'ios'),(gen_random_uuid(),'android');`)
	require.NoError(t, err)
	// Prior ledger entries belong to the already-merged schema; do not renumber.
	for i := range schemaMigrations {
		_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES($1)", fmt.Sprintf("%03d_ios_mdm", i+1))
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES('alerts_v2_20260908'),('alerts_v2_review_20260908')")
	require.NoError(t, err)
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for n := 0; n < 4; n++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- MigrateSchema(ctx) }()
	}
	wg.Wait()
	close(results)
	for err = range results {
		require.NoError(t, err)
	}
	var epoch uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "SELECT ios_enrollment_generation FROM devices WHERE platform='ios'").Scan(&epoch))
	require.NotEqual(t, uuid.Nil, epoch)
	require.NoError(t, MigrateSchema(ctx))
	var unchanged uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "SELECT ios_enrollment_generation FROM devices WHERE platform='ios'").Scan(&unchanged))
	require.Equal(t, epoch, unchanged)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM publish_schema_migrations WHERE name='ios_app_compliance_20260908'").Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM devices WHERE platform='android' AND ios_enrollment_generation IS NOT NULL").Scan(&count))
	require.Zero(t, count)
}
