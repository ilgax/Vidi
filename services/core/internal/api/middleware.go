package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// internalApiKey guards inter-service endpoints (/internal/*). When unset the
// service refuses to start (see main.go), so checks below can fail closed.
var internalApiKey = os.Getenv("INTERNAL_API_KEY")

func requireInternalAuth(w http.ResponseWriter, r *http.Request) bool {
	if internalApiKey == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Key")), []byte(internalApiKey)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func requireDnsKeyAuth(w http.ResponseWriter, r *http.Request) bool {
	if dnsApiKey == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-DNS-Key")), []byte(dnsApiKey)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

type ctxTeacherKey struct{}

type teacherCtx struct {
	ID        uuid.UUID
	Role      string
	ActorID   uuid.UUID
	ActorRole string
}

func teacherFromCtx(ctx context.Context) teacherCtx {
	v, _ := ctx.Value(ctxTeacherKey{}).(teacherCtx)
	return v
}

type auditResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(body)
}

func isTeacherMutation(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/teacher/") {
		return false
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// RequireTeacher validates teacher/dev JWTs, supports dev impersonation, and
// records every successful state-changing teacher API request at the boundary.
// This makes audit coverage fail-safe for new mutation endpoints: a route must
// deliberately opt out rather than remembering to opt in.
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
			if errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, "user not found", http.StatusUnauthorized)
			} else {
				// A database outage does not invalidate the caller's session.
				slog.Error("teacher authentication database lookup failed", "err", err)
				w.Header().Set("Retry-After", "5")
				http.Error(w, "authentication temporarily unavailable", http.StatusServiceUnavailable)
			}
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
			if targetRole != "teacher" {
				http.Error(w, "teacher access required", http.StatusForbidden)
				return
			}
			effectiveID = targetID
			effectiveRole = targetRole
		}

		t := teacherCtx{
			ID:        effectiveID,
			Role:      effectiveRole,
			ActorID:   identity.UserID,
			ActorRole: role,
		}
		ctx := context.WithValue(r.Context(), ctxTeacherKey{}, t)
		if effectiveRole == "teacher" {
			lockedCtx, releaseOwnership, lockErr := acquireTeacherOwnership(ctx, effectiveID)
			if lockErr != nil {
				http.Error(w, "student ownership is changing; retry shortly", http.StatusServiceUnavailable)
				return
			}
			defer releaseOwnership()
			ctx = lockedCtx
		}
		recorder := &auditResponseWriter{ResponseWriter: w}
		if effectiveRole != "dev" || r.Header.Get("X-Impersonate") != "" {
			servePanelDevicePrivacy(next, recorder, r.WithContext(ctx))
		} else {
			// Developers see internal IDs but may still follow a teacher-facing
			// dvc_ link; resolve it on the way in without projecting the response.
			r = r.WithContext(ctx)
			if err := resolvePanelDeviceRequest(r); err != nil {
				http.Error(w, "invalid device reference", http.StatusBadRequest)
				return
			}
			next.ServeHTTP(recorder, r)
		}

		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		if isTeacherMutation(r) && status < http.StatusBadRequest {
			actorID, actorRole := auditActor(t)
			go auditEventWithDB(
				context.Background(), db.Pool,
				actorID.String(), actorRole,
				"teacher.http."+strings.ToLower(r.Method),
				"teacher_api", r.URL.Path,
			)
		}
	})
}

func auditActor(t teacherCtx) (uuid.UUID, string) {
	if t.ActorID != uuid.Nil {
		return t.ActorID, t.ActorRole
	}
	return t.ID, t.Role
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": v})
}

func writeJSONMeta(w http.ResponseWriter, status int, v any, meta map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": v, "meta": meta})
}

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

// requireOwnedDevice writes the error response and returns false unless the
// teacher owns the device. A lookup failure is an outage, not a missing device.
func requireOwnedDevice(w http.ResponseWriter, r *http.Request, deviceID uuid.UUID, t teacherCtx) bool {
	owned, err := deviceOwned(r.Context(), dbForContext(r.Context()), deviceID, t)
	switch {
	case isNoRows(err):
		http.Error(w, "device not found", http.StatusNotFound)
	case err != nil:
		slog.Error("device ownership lookup failed", "device_id", deviceID, "err", err)
		http.Error(w, "device lookup unavailable", http.StatusServiceUnavailable)
	case !owned:
		http.Error(w, "forbidden", http.StatusForbidden)
	default:
		return true
	}
	return false
}

type scanner interface {
	Scan(dest ...any) error
}
