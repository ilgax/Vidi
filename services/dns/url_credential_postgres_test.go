//go:build integration

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestURLCredentialPostgres(t *testing.T) {
	resetCredentialTestState(t)
	now := time.Now()
	urlCredentialState.now = func() time.Time { return now }
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL required")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// Temporary schema isolated from Core/Admin fixtures and production data.
	schema := "dns_v2_auth_test"
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	testPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer testPool.Close()
	old := dbPool
	oldLimiter := dohPreAuthLimiter
	defer func() { dbPool = old; dohPreAuthLimiter = oldLimiter }()
	dbPool = testPool
	dohPreAuthLimiter = newTokenBucketLimiter(1000, 10000)
	_, err = testPool.Exec(ctx, `CREATE TABLE devices(id uuid PRIMARY KEY,removed_at timestamptz,dns_credential_hash bytea,dns_credential_last_used_at timestamptz)`)
	if err != nil {
		t.Fatal(err)
	}
	id := "dcb2d0a0-1c09-40d8-a712-15fafaa9ca0c"
	secret := strings.Repeat("A", 43)
	hash := sha256.Sum256([]byte(secret))
	_, err = testPool.Exec(ctx, `INSERT INTO devices(id,dns_credential_hash) VALUES($1,$2)`, id, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	auth := func(id, token string) error {
		_, err := authenticateDoH(httptest.NewRequest("GET", "/dns-query/"+id+"/"+token, nil))
		return err
	}
	if err = auth(id, secret); err != nil {
		t.Fatal(err)
	}
	active, err := deviceAuthLookup(ctx, id)
	if err != nil || !active {
		t.Fatal("shared Android authorization failed")
	}
	var used bool
	if err = testPool.QueryRow(ctx, `SELECT dns_credential_last_used_at IS NOT NULL FROM devices WHERE id=$1`, id).Scan(&used); err != nil || !used {
		t.Fatal("missing auth evidence")
	}
	if !errors.Is(auth("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", secret), errAuthDeviceRejected) {
		t.Fatal("unknown device accepted")
	}
	// Keep A positively cached when its first observation becomes due again.
	now = now.Add(credentialUseInterval - time.Second)
	if err = auth(id, secret); err != nil {
		t.Fatal(err)
	}
	rotated := strings.Repeat("B", 42) + "A"
	newHash := sha256.Sum256([]byte(rotated))
	_, err = testPool.Exec(ctx, `UPDATE devices SET dns_credential_hash=$2,dns_credential_last_used_at=NULL WHERE id=$1`, id, newHash[:])
	if err != nil {
		t.Fatal(err)
	}
	if err = auth(id, rotated); err != nil {
		t.Fatal("new credential should work immediately", err)
	}
	var bUsed time.Time
	if err = testPool.QueryRow(ctx, `SELECT dns_credential_last_used_at FROM devices WHERE id=$1`, id).Scan(&bUsed); err != nil {
		t.Fatal("B did not record use immediately after rotation", err)
	}
	// A is still authenticated from cache, but its due observation must not
	// overwrite B or count as a successful five-minute sample.
	now = now.Add(time.Second)
	if err = auth(id, secret); err != nil {
		t.Fatal("cached A should retain bounded grace", err)
	}
	aKey := credentialCacheKey{id: id, digest: hash}
	if !urlCredentialState.used[aKey].next.Equal(now.Add(credentialUseRetryInterval)) {
		t.Fatal("zero-row update counted as persisted")
	}
	if persisted, persistErr := persistURLCredentialUse(ctx, id, hash[:]); persistErr != nil || persisted {
		t.Fatal("stale verifier must report zero rows", persistErr)
	}
	var afterA time.Time
	if err = testPool.QueryRow(ctx, `SELECT dns_credential_last_used_at FROM devices WHERE id=$1`, id).Scan(&afterA); err != nil || !afterA.Equal(bUsed) {
		t.Fatal("stale A modified B evidence", err)
	}
	now = now.Add(credentialAuthTTL)
	if !errors.Is(auth(id, secret), errAuthInvalidToken) {
		t.Fatal("old credential accepted")
	}
	if err = auth(id, rotated); err != nil {
		t.Fatal(err)
	}
	_, err = testPool.Exec(ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
	if persisted, persistErr := persistURLCredentialUse(ctx, id, newHash[:]); persistErr != nil || persisted {
		t.Fatal("removed device must report zero rows", persistErr)
	}
	if err = testPool.QueryRow(ctx, `SELECT dns_credential_last_used_at FROM devices WHERE id=$1`, id).Scan(&afterA); err != nil || !afterA.Equal(bUsed) {
		t.Fatal("removed device observation modified evidence", err)
	}
	now = now.Add(credentialAuthTTL)
	if !errors.Is(auth(id, rotated), errAuthDeviceRejected) {
		t.Fatal("removed device accepted")
	}
	active, err = deviceAuthLookup(ctx, id)
	if err != nil || active {
		t.Fatal("shared active-device rejection failed")
	}
}
