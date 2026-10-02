//go:build integration

package db

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// Installations that recorded alerts_v2_20260908 before alert deletion shipped
// never re-run incidents.sql, so the dismissal column needs its own step.
func TestIncidentDismissalsMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	schema := "incident_dismissals_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	_, err = pool.Exec(ctx, `CREATE TABLE publish_schema_migrations(name text PRIMARY KEY,applied_at timestamptz DEFAULT now());
CREATE TABLE incident_acknowledgements(incident_id uuid,user_id uuid,acknowledged_at timestamptz NOT NULL,PRIMARY KEY(incident_id,user_id));`)
	require.NoError(t, err)
	for i := range schemaMigrations {
		_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES($1)", fmt.Sprintf("%03d_ios_mdm", i+1))
		require.NoError(t, err)
	}
	for _, name := range []string{"alerts_v2_20260908", "alerts_v2_review_20260908", "ios_app_compliance_20260908", "ios_compliance_observation_time_20260909", "android_vpn_resilience_20260909", "native_companion_retirement_20260909", "android_app_access_20260910", "student_transfer_history_20260911", "device_blackbox_20260915", "relay_sensitive_commands_20260916", "ios_app_remediation_20260916", "ios_profile_integrity_20260916", "android_dns_retry_20260919", "device_operations_20260922", "runner_health_expectations_20260925", "ios_secure_lock_20261001", "device_app_history_20261002"} {
		_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES($1)", name)
		require.NoError(t, err)
	}
	require.NoError(t, MigrateSchema(ctx))
	require.NoError(t, MigrateSchema(ctx))
	var columns int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='incident_acknowledgements' AND column_name='dismissed_occurrence_count'`).Scan(&columns))
	require.Equal(t, 1, columns)
	var applied int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM publish_schema_migrations WHERE name='incident_dismissals_20261001'`).Scan(&applied))
	require.Equal(t, 1, applied)
}
