package db

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DB interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Ping(ctx context.Context) error
	Close()
}

var Pool DB

func Init() error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL not set")
	}

	// pgx doesn't support the +asyncpg dialect used by SQLAlchemy
	if len(dsn) > 10 && dsn[:11] == "postgresql+" {
		// Find the first ':' after 'postgresql+'
		for i := 11; i < len(dsn); i++ {
			if dsn[i] == ':' {
				dsn = "postgres" + dsn[i:]
				break
			}
		}
	}

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("invalid DSN: %w", err)
	}

	config.MaxConns = 20
	config.MinConns = 2
	config.MaxConnLifetime = 30 * time.Minute
	config.MaxConnIdleTime = 5 * time.Minute
	config.HealthCheckPeriod = 1 * time.Minute

	// Retry loop: wait for Postgres to be ready
	var pool *pgxpool.Pool
	maxRetries := 10
	for i := 0; i < maxRetries; i++ {
		pool, err = pgxpool.NewWithConfig(context.Background(), config)
		if err == nil {
			if err = pool.Ping(context.Background()); err == nil {
				slog.Info("database connected successfully")
				Pool = pool
				return nil
			}
		}
		// Close the failed pool so connections are released before retrying.
		if pool != nil {
			pool.Close()
		}

		slog.Warn("database not ready, retrying...", "attempt", i+1, "max", maxRetries, "err", err)
		time.Sleep(3 * time.Second)
	}

	return fmt.Errorf("failed to connect to database after %d attempts: %w", maxRetries, err)
}
