package pgsql

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"
)

func TestVidiPoolLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		value   string
		maximum int
	}{
		{"default", "unset", 8}, {"override", "3", 3}, {"minimum", "1", 1},
		{"empty", "", 0}, {"unlimited", "0", 0}, {"negative", "-1", 0},
		{"invalid", "bad", 0}, {"overflow", "2147483648", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NANOMDM_DB_MAX_CONNS", tc.value)
			if tc.value == "unset" {
				_ = os.Unsetenv("NANOMDM_DB_MAX_CONNS")
			}
			db, err := sql.Open("postgres", "host=127.0.0.1 port=1 sslmode=disable")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			err = configureVidiPool(db)
			if tc.maximum == 0 {
				if err == nil {
					t.Fatal("invalid pool limit accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := db.Stats().MaxOpenConnections; got != tc.maximum {
				t.Fatalf("maximum = %d, want %d", got, tc.maximum)
			}
		})
	}
}

func TestVidiPoolPostgres(t *testing.T) {
	dsn := os.Getenv("VIDI_POOL_TEST_DSN")
	if dsn == "" {
		t.Skip("VIDI_POOL_TEST_DSN is not set")
	}
	t.Setenv("NANOMDM_DB_MAX_CONNS", "2")
	storage, err := New(WithDSN(dsn))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := storage.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := storage.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	waitCtx, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	extra, err := storage.db.Conn(waitCtx)
	if extra != nil {
		_ = extra.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("saturated pool error = %v", err)
	}
	if storage.db.Stats().OpenConnections != 2 {
		t.Fatal("pool exceeded its budget")
	}
	_ = first.Close()
	if err := storage.db.PingContext(ctx); err != nil {
		t.Fatalf("pool did not recover: %v", err)
	}
}
