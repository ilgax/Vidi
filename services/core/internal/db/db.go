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

var (
	Pool        DB
	NanoMDMPool DB
)

func Init() error {
	pool, err := connect("DATABASE_URL", 20, 2)
	if err != nil {
		return err
	}
	Pool = pool
	if err := MigrateSchema(context.Background()); err != nil {
		pool.Close()
		return fmt.Errorf("migrate application schema: %w", err)
	}
	if err := CheckRequiredSchema(context.Background()); err != nil {
		pool.Close()
		return fmt.Errorf("check application schema: %w", err)
	}
	return nil
}

func InitNanoMDM() error {
	pool, err := connect("NANOMDM_DATABASE_URL", 4, 1)
	if err != nil {
		return err
	}
	NanoMDMPool = pool
	return nil
}

func connect(envName string, maxConns, minConns int32) (DB, error) {
	dsn := os.Getenv(envName)
	if dsn == "" {
		return nil, fmt.Errorf("%s not set", envName)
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
		return nil, fmt.Errorf("invalid %s: %w", envName, err)
	}

	config.MaxConns = maxConns
	config.MinConns = minConns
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
				slog.Info("database connected successfully", "source", envName)
				return pool, nil
			}
		}
		// Close the failed pool so connections are released before retrying.
		if pool != nil {
			pool.Close()
		}

		slog.Warn("database not ready, retrying...", "attempt", i+1, "max", maxRetries, "err", err)
		time.Sleep(3 * time.Second)
	}

	return nil, fmt.Errorf("failed to connect using %s after %d attempts: %w", envName, maxRetries, err)
}
