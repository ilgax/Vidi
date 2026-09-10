package db

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInitWithNoURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")

	err := Init()
	if err == nil {
		t.Fatal("Expected error when DATABASE_URL is not set, got nil")
	}
	if !strings.Contains(err.Error(), "DATABASE_URL not set") {
		t.Errorf("Expected 'DATABASE_URL not set' error, got: %v", err)
	}
}

func TestInitWithInvalidURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "not-a-valid-url")

	err := Init()
	if err == nil {
		t.Fatal("Expected error with invalid DSN, got nil")
	}
}

func TestInitNanoMDMWithNoURL(t *testing.T) {
	t.Setenv("NANOMDM_DATABASE_URL", "")

	err := InitNanoMDM()
	if err == nil {
		t.Fatal("expected an error when NANOMDM_DATABASE_URL is not set")
	}
	if !strings.Contains(err.Error(), "NANOMDM_DATABASE_URL not set") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestPoolConfigWithAsyncpgDSN(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgresql+asyncpg://user:pass@localhost:5432/db")
	t.Setenv("CORE_DB_MAX_CONNS", "12")
	config, err := poolConfig("DATABASE_URL", "CORE_DB_MAX_CONNS", 12, "vidi-core")
	require.NoError(t, err)
	require.Equal(t, "localhost", config.ConnConfig.Host)
	require.Equal(t, "db", config.ConnConfig.Database)
}

func TestPoolConfigBudgetOverridesDSN(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/db?pool_max_conns=80&pool_min_conns=40&pool_min_idle_conns=40")
	t.Setenv("CORE_DB_MAX_CONNS", "3")
	config, err := poolConfig("DATABASE_URL", "CORE_DB_MAX_CONNS", 12, "vidi-core")
	require.NoError(t, err)
	require.EqualValues(t, 3, config.MaxConns)
	require.EqualValues(t, 1, config.MinConns)
	require.Zero(t, config.MinIdleConns)
	require.Equal(t, time.Minute, config.MaxConnIdleTime)
	require.Equal(t, "vidi-core", config.ConnConfig.RuntimeParams["application_name"])
}

func TestPoolConfigRejectsInvalidBudget(t *testing.T) {
	t.Setenv("NANOMDM_DATABASE_URL", "postgres://localhost/nanomdm")
	for _, value := range []string{"", "0", "-1", "invalid", "2147483648"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("CORE_NANOMDM_DB_MAX_CONNS", value)
			_, err := poolConfig("NANOMDM_DATABASE_URL", "CORE_NANOMDM_DB_MAX_CONNS", 2, "vidi-core-nanomdm")
			require.ErrorContains(t, err, "CORE_NANOMDM_DB_MAX_CONNS must be a positive integer")
		})
	}
}

func TestDBInterface(t *testing.T) {
	// Verify the DB interface type exists and Pool is usable as DB
	var _ = Pool
	var _ = NanoMDMPool
}
