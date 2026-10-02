package db

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
)

//go:embed relay_commands.sql
var relayCommandSchema string

//go:embed runner_health_expectations.sql
var runnerHealthExpectationsSchema string

//go:embed ios_secure_lock.sql
var iosSecureLockSchema string

//go:embed incident_dismissals.sql
var incidentDismissalsSchema string

//go:embed app_history.sql
var appHistorySchema string

// txStarter is implemented by pgxpool.Pool; lightweight test doubles expose
// only the DB interface and intentionally skip real DDL.
type txStarter interface {
	Begin(context.Context) (pgx.Tx, error)
}

// schemaMigrations orders the Vidi application-schema steps that Core owns.
// The worktree historically kept all DDL in Admin's Alembic migrations; the
// iOS device-management tables below are the first Core-owned migration set.
// Each entry is applied in order exactly once inside a transaction and
// recorded in publish_schema_migrations.
var schemaMigrations = []string{
	`CREATE TABLE IF NOT EXISTS mdm_commands (
    id                UUID PRIMARY KEY,
    device_id         UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    enrollment_id     TEXT NOT NULL,
    command_uuid      UUID NOT NULL UNIQUE,
    request_type      TEXT NOT NULL,
    purpose           TEXT NOT NULL DEFAULT '',
    profile_identifier TEXT NOT NULL DEFAULT '',
    plist             TEXT NOT NULL,
    state             TEXT NOT NULL DEFAULT 'queued',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at      TIMESTAMPTZ,
    error_message     TEXT,
    acknowledged_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_mdm_commands_device_state       ON mdm_commands(device_id, state);
CREATE INDEX IF NOT EXISTS idx_mdm_commands_device_purpose     ON mdm_commands(device_id, purpose);
CREATE INDEX IF NOT EXISTS idx_mdm_commands_command_uuid       ON mdm_commands(command_uuid);`,
	`CREATE TABLE IF NOT EXISTS mdm_inventory (
    device_id         UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    payload           JSONB NOT NULL,
    captured_at       TIMESTAMPTZ NOT NULL
);`,
	`CREATE TABLE IF NOT EXISTS mdm_profiles (
    device_id        UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    identifier       TEXT NOT NULL,
    display_name     TEXT,
    version          BIGINT NOT NULL DEFAULT 1,
    installed        BOOLEAN NOT NULL DEFAULT false,
    installed_at     TIMESTAMPTZ,
    removed_at       TIMESTAMPTZ,
    PRIMARY KEY (device_id, identifier)
);`,
	`CREATE TABLE IF NOT EXISTS mdm_installed_apps (
    device_id   UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    bundle_id   TEXT NOT NULL,
    name        TEXT NOT NULL,
    version     TEXT,
    captured_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (device_id, bundle_id)
);`,
	`CREATE TABLE IF NOT EXISTS repair_tokens (
    id           UUID PRIMARY KEY,
    device_id    UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    token_hash   TEXT NOT NULL UNIQUE,
    revoked      BOOLEAN NOT NULL DEFAULT false,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ
);`,
	`CREATE TABLE IF NOT EXISTS repair_jobs (
    id             UUID PRIMARY KEY,
    device_id      UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    status         TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at   TIMESTAMPTZ,
    result         TEXT,
    error_message  TEXT
);

 CREATE INDEX IF NOT EXISTS idx_repair_jobs_device_updated ON repair_jobs(device_id, updated_at DESC);`,
	`ALTER TABLE mdm_commands
	     ADD COLUMN IF NOT EXISTS desired_revision BIGINT NOT NULL DEFAULT 0;

	 DO $$
	 BEGIN
	     IF EXISTS (
	         SELECT 1 FROM information_schema.columns
	         WHERE table_schema = current_schema()
	           AND table_name = 'mdm_profiles'
	           AND column_name = 'version'
	     ) AND NOT EXISTS (
	         SELECT 1 FROM information_schema.columns
	         WHERE table_schema = current_schema()
	           AND table_name = 'mdm_profiles'
	           AND column_name = 'observed_payload_version'
	     ) THEN
	         ALTER TABLE mdm_profiles RENAME COLUMN version TO observed_payload_version;
	     END IF;
	 END $$;
	 ALTER TABLE mdm_profiles
     ADD COLUMN IF NOT EXISTS desired_revision BIGINT NOT NULL DEFAULT 0;
 ALTER TABLE mdm_profiles
     ADD COLUMN IF NOT EXISTS observed_payload_identifier TEXT;
 ALTER TABLE mdm_profiles
     ADD COLUMN IF NOT EXISTS observed_payload_uuid TEXT;`,
	`ALTER TABLE mdm_profiles
    ALTER COLUMN observed_payload_version DROP NOT NULL,
    ALTER COLUMN observed_payload_version DROP DEFAULT;`,
	`ALTER TABLE mdm_profiles
    ADD COLUMN IF NOT EXISTS last_profile_list_at TIMESTAMPTZ;`,
	`CREATE TABLE IF NOT EXISTS mdm_installed_app_inventory (
    device_id   UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    captured_at TIMESTAMPTZ NOT NULL
 );`,
	`CREATE TABLE IF NOT EXISTS mdm_profile_list_inventory (
    device_id   UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    captured_at TIMESTAMPTZ NOT NULL
 );`,
	`CREATE TABLE IF NOT EXISTS ios_native_clients (
    device_id                    UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    credential_hash              TEXT NOT NULL UNIQUE,
    previous_credential_hash     TEXT,
    previous_credential_expires_at TIMESTAMPTZ,
    credential_rotated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    credential_revoked_at        TIMESTAMPTZ,
    apns_token                   TEXT,
    client_version               TEXT,
    family_controls_status       TEXT NOT NULL DEFAULT 'unknown',
    enforcement_status           TEXT NOT NULL DEFAULT 'unknown',
    desired_policy_revision      BIGINT NOT NULL DEFAULT 0,
    applied_policy_revision      BIGINT NOT NULL DEFAULT 0,
    last_native_contact          TIMESTAMPTZ,
    last_policy_sync             TIMESTAMPTZ,
    last_apply_result            TEXT,
    last_error_code              TEXT,
    created_at                   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (family_controls_status IN ('authorized', 'denied', 'not_determined', 'unknown')),
    CHECK (enforcement_status IN ('active', 'stale', 'error', 'unavailable', 'unknown')),
    CHECK (applied_policy_revision >= 0),
    CHECK (desired_policy_revision >= 0)
 );

 CREATE INDEX IF NOT EXISTS idx_ios_native_clients_apns_token
     ON ios_native_clients(apns_token) WHERE apns_token IS NOT NULL;`,
	`ALTER TABLE ios_native_clients
    ALTER COLUMN credential_hash DROP NOT NULL;
 ALTER TABLE ios_native_clients
     ADD COLUMN IF NOT EXISTS pending_credential_hash TEXT;
 ALTER TABLE ios_native_clients
     ADD COLUMN IF NOT EXISTS pending_credential_rotated_at TIMESTAMPTZ;
 ALTER TABLE ios_native_clients
     ADD COLUMN IF NOT EXISTS pending_credential_command_uuid UUID;`,
	`CREATE INDEX IF NOT EXISTS idx_repair_jobs_pending_updated
     ON repair_jobs(updated_at) WHERE status='repairing';`,
}

// MigrateSchema applies the Core-owned migration steps on the Vidi
// application database. It is idempotent and fails closed: any applied
// migration that fails aborts startup so the service never runs against a
// partially migrated schema.
func MigrateSchema(ctx context.Context) error {
	if Pool == nil {
		return fmt.Errorf("database pool is unavailable")
	}
	starter, ok := Pool.(txStarter)
	if !ok {
		// Test doubles exposing only the DB interface cannot execute real DDL;
		// Core-only tests run against lightweight fakes and skip migration.
		slog.Warn("database pool does not support transactions; skipping schema migrations")
		return nil
	}

	tx, err := starter.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin schema migration: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize rolling Core startup before creating or checking the ledger.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(72420908)`); err != nil {
		return fmt.Errorf("lock schema migration: %w", err)
	}

	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS publish_schema_migrations (
		name       TEXT PRIMARY KEY,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("create migration ledger: %w", err)
	}

	for i, step := range append(append([]string{}, schemaMigrations...), incidentSchema, incidentReviewSchema, iosComplianceSchema, iosComplianceObservationTimeSchema, VPNResilienceSchema, nativeRetirementSchema, AppAccessSchema, TransferHistorySchema, blackboxSchema, relayCommandSchema, iosAppRemediationSchema, iosProfileIntegritySchema, DNSRetrySchema, deviceOperationsSchema, runnerHealthExpectationsSchema, iosSecureLockSchema, incidentDismissalsSchema, appHistorySchema) {
		name := fmt.Sprintf("%03d_ios_mdm", i+1)
		if i == len(schemaMigrations) {
			name = "alerts_v2_20260908"
		}
		if i == len(schemaMigrations)+1 {
			name = "alerts_v2_review_20260908"
		}
		if i == len(schemaMigrations)+2 {
			name = "ios_app_compliance_20260908"
		}
		if i == len(schemaMigrations)+3 {
			name = "ios_compliance_observation_time_20260909"
		}
		if i == len(schemaMigrations)+4 {
			name = "android_vpn_resilience_20260909"
		}
		if i == len(schemaMigrations)+5 {
			name = "native_companion_retirement_20260909"
		}
		if i == len(schemaMigrations)+6 {
			name = "android_app_access_20260910"
		}
		if i == len(schemaMigrations)+7 {
			name = "student_transfer_history_20260911"
		}
		if i == len(schemaMigrations)+8 {
			name = "device_blackbox_20260915"
		}
		if i == len(schemaMigrations)+9 {
			name = "relay_sensitive_commands_20260916"
		}
		if i == len(schemaMigrations)+10 {
			name = "ios_app_remediation_20260916"
		}
		if i == len(schemaMigrations)+11 {
			name = "ios_profile_integrity_20260916"
		}
		if i == len(schemaMigrations)+12 {
			name = "android_dns_retry_20260919"
		}
		if i == len(schemaMigrations)+13 {
			name = "device_operations_20260922"
		}
		if i == len(schemaMigrations)+14 {
			name = "runner_health_expectations_20260925"
		}
		if i == len(schemaMigrations)+15 {
			name = "ios_secure_lock_20261001"
		}
		if i == len(schemaMigrations)+16 {
			name = "incident_dismissals_20261001"
		}
		if i == len(schemaMigrations)+17 {
			name = "device_app_history_20261002"
		}
		var exists string
		if err := tx.QueryRow(ctx,
			`SELECT name FROM publish_schema_migrations WHERE name = $1`, name,
		).Scan(&exists); err == nil {
			continue
		} else if err != pgx.ErrNoRows {
			return fmt.Errorf("check migration %s: %w", name, err)
		}

		if _, err := tx.Exec(ctx, step); err != nil {
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO publish_schema_migrations (name) VALUES ($1)`, name,
		); err != nil {
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		slog.Info("applied schema migration", "name", name)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit schema migrations: %w", err)
	}
	return nil
}

const requiredApplicationSchemaQuery = `
SELECT EXISTS (
    SELECT 1
    FROM information_schema.columns
    WHERE table_schema = current_schema()
      AND table_name = 'devices'
      AND column_name = 'removed_at'
) AND (
    SELECT count(*) = 10
    FROM information_schema.columns
    WHERE table_schema = current_schema()
      AND ((table_name = 'enrollment_tokens'
            AND column_name IN ('target_platform', 'ios_dns_config', 'ios_dns_source', 'dns_credential_nonce', 'dns_credential_hash', 'dns_credential_created_at'))
           OR (table_name = 'devices' AND column_name IN ('ios_dns_config','dns_credential_hash','dns_credential_created_at','dns_credential_last_used_at')))
) AND (
    SELECT count(*) = 6 FROM information_schema.tables
    WHERE table_schema = current_schema() AND table_name IN
    ('dev_auth_policy','dev_auth_transactions','dev_portal_sessions','dev_control_elevations','dev_device_state','dev_control_audit')
)`

// CheckRequiredSchema verifies the minimum Alembic-owned schema required by
// the current Core binary. Core does not create these columns; Admin's
// entrypoint must finish `alembic upgrade head` before Core is started.
func CheckRequiredSchema(ctx context.Context) error {
	if Pool == nil {
		return fmt.Errorf("database pool is unavailable")
	}

	var ready bool
	if err := Pool.QueryRow(ctx, requiredApplicationSchemaQuery).Scan(&ready); err != nil {
		return fmt.Errorf("check required application schema: %w", err)
	}
	if !ready {
		return fmt.Errorf("required application schema is not migrated: device/enrollment columns or developer controls tables are missing; run Admin alembic upgrade head")
	}
	return nil
}
