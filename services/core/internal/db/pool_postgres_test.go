package db

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// Opt-in: uses only SELECT statements against a disposable local PostgreSQL.
func TestPoolBudgetPostgres(t *testing.T) {
	dsn := os.Getenv("VIDI_POOL_TEST_DSN")
	if dsn == "" {
		t.Skip("VIDI_POOL_TEST_DSN is not set")
	}
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("CORE_DB_MAX_CONNS", "12")
	config, err := poolConfig("DATABASE_URL", "CORE_DB_MAX_CONNS", 12, "vidi-core")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()

	// Saturation must queue and respect cancellation, rather than open more
	// connections. Release everything before the subsequent request burst.
	held := make([]*pgxpool.Conn, 0, config.MaxConns)
	defer func() {
		for _, conn := range held {
			conn.Release()
		}
	}()
	for range config.MaxConns {
		conn, err := pool.Acquire(ctx)
		require.NoError(t, err)
		held = append(held, conn)
	}
	limited, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	extra, err := pool.Acquire(limited)
	stop()
	if extra != nil {
		extra.Release()
	}
	require.ErrorIs(t, err, context.DeadlineExceeded)
	for _, conn := range held {
		conn.Release()
	}
	held = nil

	var group sync.WaitGroup
	errors := make(chan error, 48)
	for range 48 {
		group.Go(func() {
			_, err := pool.Exec(ctx, "SELECT pg_sleep(0.01)")
			errors <- err
		})
	}
	group.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.LessOrEqual(t, pool.Stat().TotalConns(), config.MaxConns)
	var applicationName string
	require.NoError(t, pool.QueryRow(ctx, "SHOW application_name").Scan(&applicationName))
	require.Equal(t, "vidi-core", applicationName)
	t.Logf("48 concurrent requests completed; connections=%d, waiting for idle cleanup", pool.Stat().TotalConns())

	deadline := time.Now().Add(95 * time.Second)
	for pool.Stat().TotalConns() > config.MinConns && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	require.LessOrEqual(t, pool.Stat().TotalConns(), config.MinConns)
	t.Logf("idle connections after cleanup: %d", pool.Stat().TotalConns())
}
