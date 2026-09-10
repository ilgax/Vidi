package main

import (
	"strings"
	"testing"
	"time"
)

func TestDatabasePoolBudgetOverridesDSN(t *testing.T) {
	t.Setenv("DNS_DB_MAX_CONNS", "2")
	config, err := databasePoolConfig("postgresql+asyncpg://localhost/db?pool_max_conns=80&pool_min_conns=40&pool_min_idle_conns=40")
	if err != nil {
		t.Fatal(err)
	}
	if config.MaxConns != 2 || config.MinConns != 1 || config.MinIdleConns != 0 {
		t.Fatalf("DSN escaped the connection budget: max=%d min=%d min_idle=%d", config.MaxConns, config.MinConns, config.MinIdleConns)
	}
	if config.MaxConnIdleTime != time.Minute || config.ConnConfig.RuntimeParams["application_name"] != "vidi-dns" {
		t.Fatal("idle cleanup or connection identification missing")
	}
}

func TestDatabasePoolRejectsInvalidBudget(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "invalid", "2147483648"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("DNS_DB_MAX_CONNS", value)
			_, err := databasePoolConfig("postgres://localhost/db")
			if err == nil || !strings.Contains(err.Error(), "DNS_DB_MAX_CONNS must be a positive integer") {
				t.Fatalf("invalid budget %q was not rejected: %v", value, err)
			}
		})
	}
}
