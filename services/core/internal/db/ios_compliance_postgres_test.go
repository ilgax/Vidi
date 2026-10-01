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
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing_feature_%t", existing), func(t *testing.T) { testIOSComplianceMigration(t, existing) })
	}
}

func testIOSComplianceMigration(t *testing.T, existing bool) {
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
	_, err = pool.Exec(ctx, `CREATE TABLE users(id uuid PRIMARY KEY);
 CREATE TABLE enrollment_tokens(pre_device_id uuid,created_at timestamptz);
 CREATE TABLE devices(id uuid PRIMARY KEY,platform text,removed_at timestamptz,app_block_policy_revision bigint,management_ready_at timestamptz,last_management_checkin timestamptz,ios_enrollment_generation uuid);
 CREATE TABLE incidents(id uuid PRIMARY KEY);
 CREATE TABLE ios_native_clients(device_id uuid PRIMARY KEY);
 CREATE TABLE mdm_commands(purpose text,plist text,state text,completed_at timestamptz,error_message text);
 CREATE TABLE mdm_profile_list_inventory(device_id uuid PRIMARY KEY,captured_at timestamptz);
 CREATE TABLE mdm_profiles(device_id uuid,identifier text);
 CREATE TABLE publish_schema_migrations(name text PRIMARY KEY,applied_at timestamptz NOT NULL DEFAULT now());
 INSERT INTO devices(id,platform) VALUES(gen_random_uuid(),'ios'),(gen_random_uuid(),'android');`)
	require.NoError(t, err)
	// Prior ledger entries belong to the already-merged schema; do not renumber.
	for i := range schemaMigrations {
		_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES($1)", fmt.Sprintf("%03d_ios_mdm", i+1))
		require.NoError(t, err)
	}
	_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES('alerts_v2_20260908'),('alerts_v2_review_20260908'),('device_blackbox_20260915'),('device_operations_20260922'),('ios_secure_lock_20261001')")
	require.NoError(t, err)
	if existing {
		_, err = pool.Exec(ctx, iosComplianceSchema)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO publish_schema_migrations(name) VALUES('ios_app_compliance_20260908');
 INSERT INTO incidents VALUES(gen_random_uuid());
 CREATE TABLE incident_deliveries(id uuid PRIMARY KEY,incident_id uuid REFERENCES incidents(id),status text);
 INSERT INTO incident_deliveries SELECT gen_random_uuid(),id,'delivered' FROM incidents;
 INSERT INTO ios_compliance_enrollments(device_id,generation,seed_ciphertext,seed_key_version,seed_fingerprint,last_sequence,last_success_at,freshness,follow_up)
 SELECT id,ios_enrollment_generation,decode('001122','hex'),'test-version','test-fingerprint',42,now()-interval '1 hour','checked',false FROM devices WHERE platform='ios';
 INSERT INTO ios_compliance_scans(sequence,id,device_id,generation,command_uuid,requested_apps,policy_fingerprint,trigger,scheduled_at,response_at,processed_at,state)
 SELECT 42,gen_random_uuid(),device_id,generation,gen_random_uuid(),'{}','test','test',now()-interval '2 hours',now()-interval '1 hour',now()-interval '1 hour','retired' FROM ios_compliance_enrollments;
 INSERT INTO ios_compliance_apps(device_id,generation,bundle_id,display_name,observation,source_sequence,incident_id)
 SELECT device_id,generation,'com.test.app','Test','present',42,(SELECT id FROM incidents) FROM ios_compliance_enrollments;`)
		require.NoError(t, err)
	}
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
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM publish_schema_migrations WHERE name='ios_compliance_observation_time_20260909'").Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM publish_schema_migrations WHERE name='android_vpn_resilience_20260909'").Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM publish_schema_migrations WHERE name='ios_app_remediation_20260916'").Scan(&count))
	require.Equal(t, 1, count)
	for _, table := range []string{"ios_app_remediations", "ios_app_remediation_devices", "ios_app_remediation_commands"} {
		var present bool
		require.NoError(t, pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&present))
		require.True(t, present)
	}
	var uniqueIndex bool
	require.NoError(t, pool.QueryRow(ctx, "SELECT indisunique FROM pg_index WHERE indexrelid='ios_app_remediation_authority'::regclass").Scan(&uniqueIndex))
	require.True(t, uniqueIndex)
	var recoveryTable bool
	require.NoError(t, pool.QueryRow(ctx, "SELECT to_regclass('vpn_recovery_requests') IS NOT NULL").Scan(&recoveryTable))
	require.True(t, recoveryTable)
	if existing {
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM ios_compliance_enrollments WHERE last_sequence=42 AND seed_ciphertext=decode('001122','hex') AND seed_key_version='test-version' AND seed_fingerprint='test-fingerprint' AND last_success_at IS NULL AND follow_up AND due_since IS NOT NULL AND required_at IS NOT NULL`).Scan(&count))
		require.Equal(t, 1, count)
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM ios_compliance_scans WHERE sequence=42 AND observed_at IS NULL AND response_at<now()-interval '59 minutes'").Scan(&count))
		require.Equal(t, 1, count)
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM ios_compliance_apps a JOIN incident_deliveries d ON d.incident_id=a.incident_id WHERE observation='present' AND source_sequence=42 AND d.status='delivered'").Scan(&count))
		require.Equal(t, 1, count)
		_, err = pool.Exec(ctx, "UPDATE ios_compliance_enrollments SET last_success_at=now(),follow_up=false,required_at=NULL,due_since=NULL")
		require.NoError(t, err)
		require.NoError(t, MigrateSchema(ctx))
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM ios_compliance_enrollments WHERE last_success_at IS NOT NULL AND NOT follow_up AND required_at IS NULL").Scan(&count))
		require.Equal(t, 1, count)
	}
}
