//go:build integration

package api

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestUpdateRestrictionLiftsAtTargetBuild(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer admin.Close()
	schema := "update_restriction_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TABLE devices (id uuid PRIMARY KEY, protection_health jsonb,
		update_restricted_version_code bigint)`)
	require.NoError(t, err)

	device := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO devices VALUES ($1, '{"vpn_recovery":{"version_code":1607}}', 1609)`, device)
	require.NoError(t, err)
	scoped := withDBPool(ctx, pool)

	clearReachedUpdateRestriction(scoped, device.String())
	var target *int64
	require.NoError(t, pool.QueryRow(ctx, `SELECT update_restricted_version_code FROM devices`).Scan(&target))
	require.NotNil(t, target, "an older build must stay restricted")

	_, err = pool.Exec(ctx, `UPDATE devices SET protection_health='{"vpn_recovery":{"version_code":1609}}'`)
	require.NoError(t, err)
	clearReachedUpdateRestriction(scoped, device.String())
	require.NoError(t, pool.QueryRow(ctx, `SELECT update_restricted_version_code FROM devices`).Scan(&target))
	require.Nil(t, target, "reaching the target build must lift the restriction")
}
