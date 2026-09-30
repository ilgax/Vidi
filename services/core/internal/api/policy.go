package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/net/idna"
)

const policyBodyLimit = 16 * 1024

// decodeSingleJSON accepts exactly one JSON value and rejects a second value
// or any non-whitespace trailing bytes.
func decodeSingleJSON(r *http.Request, target any) error {
	return decodeJSONBody(r, target, false)
}

// decodeStrictJSON is decodeSingleJSON that also rejects unknown fields.
func decodeStrictJSON(r *http.Request, target any) error {
	return decodeJSONBody(r, target, true)
}

func decodeJSONBody(r *http.Request, target any, disallowUnknown bool) error {
	decoder := json.NewDecoder(r.Body)
	if disallowUnknown {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON value")
		}
		return err
	}
	return nil
}

const dnsPolicyNotifyChannel = "vidi_dns_policy_changed"

type sqlExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type txStarter interface {
	Begin(context.Context) (pgx.Tx, error)
}

type dbContextKey struct{}

func withDBPool(ctx context.Context, pool db.DB) context.Context {
	return context.WithValue(ctx, dbContextKey{}, pool)
}

func dbForContext(ctx context.Context) db.DB {
	if pool, ok := ctx.Value(dbContextKey{}).(db.DB); ok && pool != nil {
		return pool
	}
	return db.Pool
}

// withDBTransaction uses a real pgx transaction when the configured pool
// supports it. Lightweight test doubles may expose only the DB interface and
// are intentionally supported as a direct-execution fallback.
func withDBTransaction(ctx context.Context, fn func(sqlExecutor) error) error {
	pool := dbForContext(ctx)
	if pool == nil {
		return fmt.Errorf("database pool is unavailable")
	}
	if starter, ok := pool.(txStarter); ok {
		tx, err := starter.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	return fn(pool)
}

// notifyDNSPolicyChanged deliberately runs after the policy transaction has
// committed; LISTEN/NOTIFY is an optimization and the DNS poll fallback keeps
// a notification failure from undoing a successful policy write.
func notifyDNSPolicyChanged(ctx context.Context) {
	if db.Pool == nil {
		return
	}
	if _, err := db.Pool.Exec(ctx, "SELECT pg_notify($1, $2)", dnsPolicyNotifyChannel, "changed"); err != nil {
		logPolicyWarning("DNS policy notification failed", err)
	}
}

func logPolicyWarning(message string, err error) {
	// Kept in a small helper so policy handlers have one non-failing logging path.
	// The concrete logger lives in the existing package-wide slog usage.
	slog.Warn(message, "err", err)
}

func normalizeDomain(raw string) (string, error) {
	domain := strings.TrimSpace(raw)
	if domain == "" || len(domain) > 253 {
		return "", fmt.Errorf("domain must be a non-empty host")
	}
	if strings.Contains(domain, "://") || strings.ContainsAny(domain, "/?#\\*\t\r\n ") {
		return "", fmt.Errorf("domain must be a host without scheme, path, IP, or wildcard")
	}
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" || net.ParseIP(domain) != nil || strings.Contains(domain, ":") {
		return "", fmt.Errorf("domain must be a hostname")
	}
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return "", fmt.Errorf("invalid domain: %w", err)
	}
	ascii = strings.ToLower(ascii)
	if len(ascii) > 253 {
		return "", fmt.Errorf("domain is too long")
	}
	for _, label := range strings.Split(ascii, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("invalid domain label")
		}
	}
	return ascii, nil
}

func parseOptionalStudentID(raw string) (*uuid.UUID, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid student_id")
	}
	return &id, nil
}
