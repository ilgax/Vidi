package db

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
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
	pool, err := connect("DATABASE_URL", "CORE_DB_MAX_CONNS", 12, "vidi-core")
	if err != nil {
		return err
	}
	Pool = &ScopedPool{Pool: pool}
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
	pool, err := connect("NANOMDM_DATABASE_URL", "CORE_NANOMDM_DB_MAX_CONNS", 2, "vidi-core-nanomdm")
	if err != nil {
		return err
	}
	NanoMDMPool = pool
	return nil
}

func poolConfig(envName, maxConnsEnv string, defaultMax int32, applicationName string) (*pgxpool.Config, error) {
	dsn := os.Getenv(envName)
	if dsn == "" {
		return nil, fmt.Errorf("%s not set", envName)
	}

	// pgx doesn't support the +asyncpg dialect used by SQLAlchemy
	if strings.HasPrefix(dsn, "postgresql+") {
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

	config.MaxConns = defaultMax
	if raw, exists := os.LookupEnv(maxConnsEnv); exists {
		value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 32)
		if err != nil || value < 1 {
			return nil, fmt.Errorf("%s must be a positive integer", maxConnsEnv)
		}
		config.MaxConns = int32(value)
	}
	config.MinConns = 1
	config.MinIdleConns = 0
	config.MaxConnLifetime = 30 * time.Minute
	config.MaxConnLifetimeJitter = 2 * time.Minute
	config.MaxConnIdleTime = time.Minute
	config.HealthCheckPeriod = 30 * time.Second
	config.ConnConfig.RuntimeParams["application_name"] = applicationName
	return config, nil
}

func connect(envName, maxConnsEnv string, defaultMax int32, applicationName string) (*pgxpool.Pool, error) {
	config, err := poolConfig(envName, maxConnsEnv, defaultMax, applicationName)
	if err != nil {
		return nil, err
	}

	// Retry loop: wait for Postgres to be ready
	var pool *pgxpool.Pool
	maxRetries := 10
	for i := 0; i < maxRetries; i++ {
		pool, err = pgxpool.NewWithConfig(context.Background(), config)
		if err == nil {
			if err = pool.Ping(context.Background()); err == nil {
				slog.Info("database connected successfully", "source", envName, "max_connections", config.MaxConns)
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
