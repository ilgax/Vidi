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

// Run the complete Core migration chain on an empty application schema, and
// retire populated pre-release state without changing MDM or compliance data.
func TestNativeRetirementMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing_%t", existing), func(t *testing.T) {
			ctx := context.Background()
			admin, err := pgxpool.New(ctx, dsn)
			require.NoError(t, err)
			schema := "native_retirement_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
CREATE TABLE devices(id uuid PRIMARY KEY,platform text,removed_at timestamptz,app_block_policy_revision bigint,management_ready_at timestamptz,last_management_checkin timestamptz);
CREATE TABLE alerts(id uuid PRIMARY KEY);
CREATE TABLE android_user_switch_events(device_id uuid,client_event_id uuid,PRIMARY KEY(device_id,client_event_id));
INSERT INTO devices(id,platform) VALUES(gen_random_uuid(),'ios');`)
			require.NoError(t, err)
			if existing {
				// Exactly the previously shipped chain and ledger names.
				_, err = pool.Exec(ctx, `CREATE TABLE publish_schema_migrations(name text PRIMARY KEY,applied_at timestamptz NOT NULL DEFAULT now())`)
				require.NoError(t, err)
				steps := append(append([]string{}, schemaMigrations...), incidentSchema, incidentReviewSchema, iosComplianceSchema, iosComplianceObservationTimeSchema, VPNResilienceSchema)
				names := []string{"alerts_v2_20260908", "alerts_v2_review_20260908", "ios_app_compliance_20260908", "ios_compliance_observation_time_20260909", "android_vpn_resilience_20260909"}
				for i, sql := range steps {
					_, err = pool.Exec(ctx, sql)
					require.NoError(t, err)
					name := fmt.Sprintf("%03d_ios_mdm", i+1)
					if i >= len(schemaMigrations) {
						name = names[i-len(schemaMigrations)]
					}
					_, err = pool.Exec(ctx, "INSERT INTO publish_schema_migrations(name) VALUES($1)", name)
					require.NoError(t, err)
				}
				_, err = pool.Exec(ctx, `INSERT INTO ios_native_clients(device_id,credential_hash,pending_credential_hash,apns_token) SELECT id,'old-capability','pending-capability','retired-token' FROM devices;
INSERT INTO mdm_commands(id,device_id,enrollment_id,command_uuid,request_type,purpose,plist,state)
SELECT gen_random_uuid(),id,'enrollment',gen_random_uuid(),'Settings',purpose,'sensitive-native-command',state FROM devices CROSS JOIN (VALUES ('ios:InstallNativeApp','pending'),('ios:NativeAppConfiguration','acknowledged'),('ios:NativeAppConfiguration','not_now')) AS old(purpose,state);
INSERT INTO mdm_commands(id,device_id,enrollment_id,command_uuid,request_type,purpose,plist,state)
SELECT gen_random_uuid(),id,'enrollment',gen_random_uuid(),'InstallProfile','repair','preserve-repair-token','pending' FROM devices;
INSERT INTO ios_compliance_enrollments(device_id,generation,seed_ciphertext,seed_key_version,seed_fingerprint) SELECT id,ios_enrollment_generation,decode('0123','hex'),'preserved-key','preserved-fingerprint' FROM devices;`)
				require.NoError(t, err)
			}
			// This fixture targets native retirement's old schema. The new
			// source-linked operation schema is exercised through real Alembic
			// by TestDeviceOperationsMigratedSchemaProbe, not replacement tables.
			_, err = pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS publish_schema_migrations(name text PRIMARY KEY,applied_at timestamptz DEFAULT now()); INSERT INTO publish_schema_migrations(name) VALUES('device_operations_20260922'),('ios_secure_lock_20261001') ON CONFLICT DO NOTHING`)
			require.NoError(t, err)
			require.NoError(t, MigrateSchema(ctx))
			require.NoError(t, MigrateSchema(ctx))
			var n int
			require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM ios_native_clients").Scan(&n))
			require.Zero(t, n)
			require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM publish_schema_migrations").Scan(&n))
			require.Equal(t, len(schemaMigrations)+16, n)
			if existing {
				require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM mdm_commands WHERE purpose LIKE 'ios:%' AND plist='' AND state IN ('failed','acknowledged') AND completed_at IS NOT NULL").Scan(&n))
				require.Equal(t, 3, n)
				require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM mdm_commands WHERE purpose='repair' AND plist='preserve-repair-token' AND state='pending' AND completed_at IS NULL").Scan(&n))
				require.Equal(t, 1, n)
				require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM ios_compliance_enrollments WHERE seed_ciphertext=decode('0123','hex') AND seed_key_version='preserved-key' AND seed_fingerprint='preserved-fingerprint'").Scan(&n))
				require.Equal(t, 1, n)
			}
		})
	}
}
