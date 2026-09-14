package db

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestObservedPayloadVersionMigrationAllowsNullWithoutDefault(t *testing.T) {
	if len(schemaMigrations) < 7 {
		t.Fatalf("expected nullable observed_payload_version migration, got %d migrations", len(schemaMigrations))
	}

	migration := strings.Join(schemaMigrations, "\n")
	for _, want := range []string{
		"ALTER COLUMN observed_payload_version DROP NOT NULL",
		"ALTER COLUMN observed_payload_version DROP DEFAULT",
	} {
		if !strings.Contains(migration, want) {
			t.Fatalf("migration set missing %q", want)
		}
	}
	profileListMigration := false
	for _, step := range schemaMigrations {
		if strings.Contains(step, "last_profile_list_at") {
			profileListMigration = true
			break
		}
	}
	if !profileListMigration {
		t.Fatal("migration set missing ProfileList freshness column")
	}
}

func TestIOSNativeClientMigrationStoresOnlyCredentialHashes(t *testing.T) {
	migration := strings.Join(schemaMigrations, "\n")
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS ios_native_clients",
		"credential_hash",
		"pending_credential_hash",
		"pending_credential_rotated_at",
		"pending_credential_command_uuid",
		"previous_credential_hash",
		"credential_revoked_at",
		"applied_policy_revision",
		"desired_policy_revision",
	} {
		if !strings.Contains(migration, want) {
			t.Fatalf("migration set missing %q", want)
		}
	}
	if strings.Contains(migration, "raw_native_credential") {
		t.Fatal("native credential schema must not persist raw credentials")
	}
}

func TestIOSNativeCredentialStagingMigrationIsIdempotentAppend(t *testing.T) {
	var stagingStep string
	for _, step := range schemaMigrations {
		if strings.Contains(step, "pending_credential_hash") {
			stagingStep = step
			break
		}
	}
	if stagingStep == "" {
		t.Fatal("credential staging migration missing")
	}
	// The staging columns are ADD COLUMN IF NOT EXISTS, so re-running against
	// an existing ios_native_clients database is safe and does not rewrite prior
	// migration history.
	if !strings.Contains(stagingStep, "ADD COLUMN IF NOT EXISTS pending_credential_hash") {
		t.Fatal("pending_credential_hash must be added idempotently")
	}
	if !strings.Contains(stagingStep, "ADD COLUMN IF NOT EXISTS pending_credential_command_uuid") {
		t.Fatal("pending_credential_command_uuid must be added idempotently")
	}
	if !strings.Contains(stagingStep, "ALTER COLUMN credential_hash DROP NOT NULL") {
		t.Fatal("credential_hash must become nullable so current credentials are never dropped")
	}
}

type schemaCheckRow struct {
	ready bool
}

func (r schemaCheckRow) Scan(dest ...any) error {
	*dest[0].(*bool) = r.ready
	return nil
}

type schemaCheckDB struct {
	ready bool
	query string
}

func (d *schemaCheckDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (d *schemaCheckDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (d *schemaCheckDB) QueryRow(_ context.Context, query string, _ ...any) pgx.Row {
	d.query = query
	return schemaCheckRow{ready: d.ready}
}

func (d *schemaCheckDB) Ping(context.Context) error { return nil }
func (d *schemaCheckDB) Close()                     {}

func TestCheckRequiredSchemaFailsClosedWhenRemovedAtIsMissing(t *testing.T) {
	oldPool := Pool
	t.Cleanup(func() { Pool = oldPool })

	missing := &schemaCheckDB{}
	Pool = missing
	if err := CheckRequiredSchema(context.Background()); err == nil {
		t.Fatal("expected missing removed_at schema to fail")
	}
	if !strings.Contains(missing.query, "information_schema.columns") ||
		!strings.Contains(missing.query, "column_name = 'removed_at'") {
		t.Fatalf("schema check query does not verify devices.removed_at: %s", missing.query)
	}
	for _, column := range []string{"target_platform", "ios_dns_config", "ios_dns_source"} {
		if !strings.Contains(missing.query, column) {
			t.Fatalf("schema check does not verify %s", column)
		}
	}

	Pool = &schemaCheckDB{ready: true}
	if err := CheckRequiredSchema(context.Background()); err != nil {
		t.Fatalf("expected migrated schema to pass: %v", err)
	}
}
