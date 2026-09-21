package backend

import (
	"context"
	"crypto/x509"
	"errors"
	"os"
	"relay/internal/dataplane"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresAuthorizationRevocation(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "relay_auth_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TABLE devices(id uuid PRIMARY KEY,ios_enrollment_generation uuid,platform text,removed_at timestamptz);
 CREATE TABLE ios_relay_identities(device_id uuid,authorized_generation uuid,authorized_identity_id uuid,authorized_fingerprint text,authorized_not_after timestamptz);
 CREATE TABLE ios_relay_devices(device_id uuid,runtime_override text);
 CREATE TABLE mdm_inventory(device_id uuid,payload jsonb);
 CREATE TABLE system_settings(key text,value jsonb);
 INSERT INTO devices VALUES('11111111-1111-1111-1111-111111111111','22222222-2222-2222-2222-222222222222','ios',NULL);
 INSERT INTO ios_relay_identities SELECT id,ios_enrollment_generation,gen_random_uuid(),repeat('a',64),now()+interval '30 days' FROM devices;
 INSERT INTO ios_relay_devices SELECT id,'enabled' FROM devices;
 INSERT INTO mdm_inventory SELECT id,'{"OSVersion":"18.6"}'::jsonb FROM devices;
 INSERT INTO system_settings VALUES('ios_relay','{"fleet_enabled":false}');`)
	if err != nil {
		t.Fatal(err)
	}
	auth := dataplane.NewMTLSAuthenticator(x509.NewCertPool())
	check := func(want int) {
		t.Helper()
		if err := RefreshAuthorization(ctx, pool, auth); err != nil {
			t.Fatal(err)
		}
		if auth.AuthorizedDevices() != want {
			t.Fatalf("authorized=%d want %d", auth.AuthorizedDevices(), want)
		}
	}
	check(1)
	for _, sql := range []string{`UPDATE ios_relay_devices SET runtime_override='disabled'`, `UPDATE ios_relay_devices SET runtime_override='inherit'`, `UPDATE devices SET removed_at=now()`, `UPDATE devices SET ios_enrollment_generation=gen_random_uuid()`, `UPDATE mdm_inventory SET payload='{}'`, `UPDATE mdm_inventory SET payload='{"OSVersion":"16.7"}'`, `UPDATE ios_relay_identities SET authorized_not_after=now()-interval '1 second'`} {
		_, e := pool.Exec(ctx, sql)
		if e != nil {
			t.Fatal(e)
		}
		check(0)
		_, e = pool.Exec(ctx, `UPDATE ios_relay_devices SET runtime_override='enabled';UPDATE devices SET removed_at=NULL,ios_enrollment_generation='22222222-2222-2222-2222-222222222222';UPDATE mdm_inventory SET payload='{"OSVersion":"26.0"}';UPDATE ios_relay_identities SET authorized_not_after=now()+interval '30 days'`)
		if e != nil {
			t.Fatal(e)
		}
		check(1)
	}
	_, err = pool.Exec(ctx, `UPDATE ios_relay_devices SET runtime_override='inherit';UPDATE system_settings SET value='{"fleet_enabled":true}'`)
	if err != nil {
		t.Fatal(err)
	}
	check(1)
}

func TestRefreshErrorKeepsDiagnosticsSecretFree(t *testing.T) {
	pg := refreshError(&pgconn.PgError{Code: "42501", Message: "permission denied for table devices"})
	if pg.Error() != "relay authorization refresh unavailable (sqlstate 42501: permission denied for table devices)" {
		t.Fatalf("permission classification: %v", pg)
	}
	other := refreshError(&pgconn.PgError{Code: "28P01", Message: `password authentication failed for user "fixture"`})
	if other.Error() != "relay authorization refresh unavailable (sqlstate 28P01)" {
		t.Fatalf("sqlstate classification: %v", other)
	}
	connection := refreshError(errors.New("dial tcp: lookup relay-db: no such host"))
	if connection.Error() != "relay authorization refresh unavailable (connection)" {
		t.Fatalf("connection classification: %v", connection)
	}
	for _, err := range []error{pg, other, connection} {
		if strings.Contains(err.Error(), "fixture") || strings.Contains(err.Error(), "relay-db") {
			t.Fatalf("diagnostic leaked detail: %v", err)
		}
	}
}
