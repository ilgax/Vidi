package db

import (
	"strings"
	"testing"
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

func TestInitWithAsyncpgDSN(t *testing.T) {
	// The asyncpg DSN should be converted to a pgx-compatible one.
	// This will fail at connection time (no real DB) but should pass parsing.
	t.Setenv("DATABASE_URL", "postgresql+asyncpg://user:pass@localhost:5432/db")

	err := Init()
	if err == nil {
		t.Fatal("Expected error (no real DB), got nil")
	}
	// Should get past DSN parsing and fail at connection, not at parse
	if strings.Contains(err.Error(), "invalid DSN") {
		t.Errorf("asyncpg DSN should be converted, got parse error: %v", err)
	}
}

func TestDBInterface(t *testing.T) {
	// Verify the DB interface type exists and Pool is usable as DB
	var _ = Pool
	var _ = NanoMDMPool
}
