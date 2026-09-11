package db

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ScopedPool keeps a teacher request on the connection holding its ownership
// gate. Legacy Pool callers and newer context-aware callers share that lease;
// no second connection is needed and handler transaction boundaries stay intact.
type ScopedPool struct{ *pgxpool.Pool }
type requestConnectionKey struct{}

func BindConnection(ctx context.Context, connection *pgxpool.Conn) context.Context {
	return context.WithValue(ctx, requestConnectionKey{}, connection)
}

func (p *ScopedPool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if connection, ok := ctx.Value(requestConnectionKey{}).(*pgxpool.Conn); ok {
		return connection.Exec(ctx, sql, args...)
	}
	return p.Pool.Exec(ctx, sql, args...)
}
func (p *ScopedPool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if connection, ok := ctx.Value(requestConnectionKey{}).(*pgxpool.Conn); ok {
		return connection.Query(ctx, sql, args...)
	}
	return p.Pool.Query(ctx, sql, args...)
}
func (p *ScopedPool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if connection, ok := ctx.Value(requestConnectionKey{}).(*pgxpool.Conn); ok {
		return connection.QueryRow(ctx, sql, args...)
	}
	return p.Pool.QueryRow(ctx, sql, args...)
}
func (p *ScopedPool) Begin(ctx context.Context) (pgx.Tx, error) {
	if connection, ok := ctx.Value(requestConnectionKey{}).(*pgxpool.Conn); ok {
		return connection.Begin(ctx)
	}
	return p.Pool.Begin(ctx)
}
func (p *ScopedPool) Ping(ctx context.Context) error {
	if connection, ok := ctx.Value(requestConnectionKey{}).(*pgxpool.Conn); ok {
		return connection.Ping(ctx)
	}
	return p.Pool.Ping(ctx)
}
