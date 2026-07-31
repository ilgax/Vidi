package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
)

// internalApiKey guards inter-service endpoints (/internal/*). When unset the
// service refuses to start (see main.go), so checks below can fail closed.
var internalApiKey = os.Getenv("INTERNAL_API_KEY")

// requireInternalAuth verifies the X-Internal-Key header against the shared
// inter-service secret. Fails closed when the secret is unset.
func requireInternalAuth(w http.ResponseWriter, r *http.Request) bool {
	if internalApiKey == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Key")), []byte(internalApiKey)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

// requireDnsKeyAuth verifies the X-DNS-Key header for DNS ingestion endpoints.
// Fails closed when the secret is unset.
func requireDnsKeyAuth(w http.ResponseWriter, r *http.Request) bool {
	if dnsApiKey == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-DNS-Key")), []byte(dnsApiKey)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

// ── Context types ─────────────────────────────────────────────────────────────

type ctxTeacherKey struct{}

// teacherCtx holds the authenticated teacher's identity.
type teacherCtx struct {
	ID        uuid.UUID
	Role      string // effective role: "teacher" | "dev"
	ActorID   uuid.UUID
	ActorRole string
}

// teacherFromCtx retrieves the teacher context injected by RequireTeacher.
func teacherFromCtx(ctx context.Context) teacherCtx {
	v, _ := ctx.Value(ctxTeacherKey{}).(teacherCtx)
	return v
}

// ── Middleware ────────────────────────────────────────────────────────────────

// RequireTeacher is a chi middleware that:
//  1. Validates the Bearer JWT in the Authorization header.
//  2. Checks the user is active and has role "teacher" or "dev".
//  3. Injects teacherCtx into the request context.
func RequireTeacher(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			http.Error(w, "missing or malformed Authorization header", http.StatusUnauthorized)
			return
		}
		tokenStr := strings.TrimPrefix(auth, "Bearer ")

		identity, err := validateJWToken(tokenStr)
		if err != nil {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}

		var role string
		var isActive bool
		var authVersion int
		if err := db.Pool.QueryRow(r.Context(),
			"SELECT role, is_active, auth_version FROM users WHERE id = $1", identity.UserID,
		).Scan(&role, &isActive, &authVersion); err != nil {
			http.Error(w, "user not found", http.StatusUnauthorized)
			return
		}
		if !isActive {
			http.Error(w, "account inactive", http.StatusUnauthorized)
			return
		}
		if authVersion != identity.AuthVersion {
			http.Error(w, "stale token", http.StatusUnauthorized)
			return
		}
		if role != "teacher" && role != "dev" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		effectiveID := identity.UserID
		effectiveRole := role
		if rawTarget := strings.TrimSpace(r.Header.Get("X-Impersonate")); rawTarget != "" {
			if role != "dev" {
				http.Error(w, "only dev accounts can impersonate", http.StatusForbidden)
				return
			}
			targetID, err := uuid.Parse(rawTarget)
			if err != nil {
				http.Error(w, "invalid impersonation target", http.StatusBadRequest)
				return
			}

			var targetActive bool
			var targetRole string
			if err := db.Pool.QueryRow(r.Context(),
				"SELECT role, is_active FROM users WHERE id = $1", targetID,
			).Scan(&targetRole, &targetActive); err != nil || !targetActive {
				http.Error(w, "impersonation target not found", http.StatusNotFound)
				return
			}
			if targetRole != "teacher" && targetRole != "dev" {
				http.Error(w, "teacher access required", http.StatusForbidden)
				return
			}
			effectiveID = targetID
			effectiveRole = targetRole
		}

		ctx := context.WithValue(r.Context(), ctxTeacherKey{}, teacherCtx{
			ID:        effectiveID,
			Role:      effectiveRole,
			ActorID:   identity.UserID,
			ActorRole: role,
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func auditActor(t teacherCtx) (uuid.UUID, string) {
	if t.ActorID != uuid.Nil {
		return t.ActorID, t.ActorRole
	}
	return t.ID, t.Role
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// writeJSON writes the standard {"data": v} envelope.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": v})
}

// auditEvent inserts a row into audit_events. Errors are only logged so that a
// missing or misconfigured audit table never breaks the happy path.
func auditEvent(ctx context.Context, actorID, actorRole, action, targetType, targetID string) {
	auditEventWithDB(ctx, db.Pool, actorID, actorRole, action, targetType, targetID)
}

func auditEventWithDB(
	ctx context.Context,
	pool db.DB,
	actorID, actorRole, action, targetType, targetID string,
) {
	_, err := pool.Exec(ctx,
		`INSERT INTO audit_events (actor_id, actor_role, action, target_type, target_id, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		actorID, actorRole, action, targetType, targetID, time.Now(),
	)
	if err != nil {
		slog.Warn("audit event failed", "action", action, "err", err)
	}
}

// deviceOwned returns true when the teacher (or dev) may manage this device.
// For dev accounts this is always true; for teachers it checks that the
// device's student was created by the teacher.
func deviceOwned(ctx context.Context, pool db.DB, deviceID uuid.UUID, t teacherCtx) (bool, error) {
	if t.Role == "dev" {
		return true, nil
	}
	var createdBy uuid.UUID
	err := pool.QueryRow(ctx,
		`SELECT u.created_by
		 FROM   devices d
		 JOIN   users   u ON u.id = d.student_id
		 WHERE  d.id = $1`,
		deviceID,
	).Scan(&createdBy)
	if err != nil {
		return false, err
	}
	return createdBy == t.ID, nil
}

// scanner is the common interface shared by pgx.Row and pgx.Rows.
type scanner interface {
	Scan(dest ...any) error
}
