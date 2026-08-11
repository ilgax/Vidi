package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ── Error classification: SELECT ──────────────────────────────────────────────

func TestCheckin_UnknownDeviceIs404(t *testing.T) {
	// Unknown device -> pgx.ErrNoRows -> 404 (authoritative removal/not-found).
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
	}
	rec := playCheckin(t, pool)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown device checkin = %d, want 404", rec.Code)
	}
}

func TestCheckin_RemovedDeviceIs404(t *testing.T) {
	// Removed device is excluded by the predicate -> pgx.ErrNoRows -> 404.
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
	}
	rec := playCheckin(t, pool)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("removed device checkin = %d, want 404", rec.Code)
	}
}

func TestCheckin_SelectDatabaseFailureIs503(t *testing.T) {
	// A transient PostgreSQL/Core failure must NOT look like removal.
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error {
					return &SimpleError{msg: "connection reset by peer"}
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			t.Fatal("checkin must not execute side effects after a SELECT failure")
			return pgconn.NewCommandTag(""), nil
		},
	}
	rec := playCheckin(t, pool)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("SELECT DB failure checkin = %d, want 503", rec.Code)
	}
}

// ── Error classification: guarded metadata UPDATE ─────────────────────────────

func TestCheckin_UpdateDatabaseFailureIs503(t *testing.T) {
	pool := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New()
			return nil
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
				return pgconn.CommandTag{}, &SimpleError{msg: "connection reset by peer"}
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	rec := playCheckin(t, pool)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("UPDATE DB failure checkin = %d, want 503", rec.Code)
	}
}

func TestCheckin_UpdateRowsAffectedZeroIs404(t *testing.T) {
	// The race guard: device became removed between lookup and update.
	pool := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New()
			return nil
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
				return pgconn.NewCommandTag("UPDATE 0"), nil
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	rec := playCheckin(t, pool)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("RowsAffected==0 checkin = %d, want 404", rec.Code)
	}
}

// ── Side-effect ordering: nothing optional before the removal guard ──────────

// checkinWithAppBlockAttempts runs a checkin that carries one app-block
// attempt and returns the recorder plus the sequence of Execs.
func checkinWithAppBlockAttempts(t *testing.T, pool *MockDB) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("SECRET_KEY", "test-secret-key")
	deviceID := uuid.MustParse("c64ec066-3df5-4082-8bb9-8a016a4772f1")
	validToken := security.GenerateDeviceToken(deviceID.String(), "test-secret-key")

	old := db.Pool
	db.Pool = pool
	t.Cleanup(func() { db.Pool = old })

	attemptedAt := time.Now().UTC().Format(time.RFC3339)
	body := `{"app_block_attempts":[{"client_event_id":"11111111-1111-1111-1111-111111111111","package_name":"com.instagram.android",` +
		`"app_label":"Instagram","reason":"daily_limit","attempted_at":"` + attemptedAt + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(body))
	req.Header.Set("X-Device-ID", validToken)
	req.RemoteAddr = "1.2.3.4:12345"
	rec := httptest.NewRecorder()
	HandleCheckin(rec, req)
	return rec
}

func TestCheckin_AppBlockAttemptsPersistedAfterRemovalGuard(t *testing.T) {
	// A successful checkin must persist app-block attempts after (and only
	// after) the guarded metadata UPDATE reports one affected row.
	var execOrder []string
	pool := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New()
			return nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			switch {
			case strings.Contains(sql, "UPDATE devices SET last_management_checkin"):
				execOrder = append(execOrder, "heartbeat_update")
				return pgconn.NewCommandTag("UPDATE 1"), nil
			case strings.Contains(sql, "INSERT INTO app_block_attempts"):
				execOrder = append(execOrder, "app_block_insert")
				return pgconn.NewCommandTag("INSERT 0 1"), nil
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	rec := checkinWithAppBlockAttempts(t, pool)

	if rec.Code != http.StatusOK {
		t.Fatalf("checkin with app-block attempts = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(execOrder) < 2 {
		t.Fatalf("expected heartbeat_update then app_block_insert, got %v", execOrder)
	}
	if execOrder[0] != "heartbeat_update" || execOrder[1] != "app_block_insert" {
		t.Fatalf("app-block persistence must run after the removal guard, got order %v", execOrder)
	}
	if !strings.Contains(rec.Body.String(), `"app_block_attempt_ack"`) {
		t.Fatalf("successful app-block checkin must acknowledge events: %s", rec.Body.String())
	}
}

func TestCheckin_RemovedDeviceDoesNotPersistAppBlockAttempts(t *testing.T) {
	execCount := 0
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	rec := checkinWithAppBlockAttempts(t, pool)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("removed device checkin with app-block attempts = %d, want 404", rec.Code)
	}
	if execCount != 0 {
		t.Fatalf("removed device must not persist app-block attempts (got %d execs)", execCount)
	}
	if strings.Contains(rec.Body.String(), `"app_block_attempt_ack"`) {
		t.Fatal("removed device must not receive an app-block acknowledgement")
	}
}

func TestCheckin_UpdateBackendFailureRunsNoSideEffects(t *testing.T) {
	// If the guarded UPDATE itself fails (503), no optional side effect may
	// run: no app-block persistence, no offline resolution, no lock/policy.
	var execCount int
	var resolveQueries int
	pool := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New()
			return nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				resolveQueries++
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
				return pgconn.CommandTag{}, &SimpleError{msg: "backend down"}
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	rec := checkinWithAppBlockAttempts(t, pool)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("UPDATE failure checkin = %d, want 503", rec.Code)
	}
	if execCount != 1 {
		t.Fatalf("UPDATE failure must not execute subsequent side effects (got %d execs)", execCount)
	}
	if resolveQueries != 0 {
		t.Fatalf("UPDATE failure must not attempt offline-alert resolution (got %d resolve queries)", resolveQueries)
	}
	if strings.Contains(rec.Body.String(), `"lock"`) {
		t.Fatal("503 response must not include lock/policy state")
	}
}
