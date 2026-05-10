package db

import (
	"context"
	"fmt"
	"os"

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

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		return fmt.Errorf("unable to create connection pool: %w", err)
	}

	Pool = pool
	return Pool.Ping(context.Background())
}
