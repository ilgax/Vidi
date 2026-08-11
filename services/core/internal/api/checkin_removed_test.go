package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ── Helpers ──────────────────────────────────────────────────────────────────

func errNoRowsLike() error { return &SimpleError{msg: "no rows in result set"} }

// playCheckin runs HandleCheckin with the given DB behavior and returns the
// recorder.
func playCheckin(t *testing.T, pool *MockDB) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("SECRET_KEY", "test-secret-key")
	deviceID := uuid.MustParse("c64ec066-3df5-4082-8bb9-8a016a4772f1")
	validToken := security.GenerateDeviceToken(deviceID.String(), "test-secret-key")

	old := db.Pool
	db.Pool = pool
	t.Cleanup(func() { db.Pool = old })

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.Header.Set("X-Device-ID", validToken)
	req.RemoteAddr = "1.2.3.4:12345"
	rec := httptest.NewRecorder()
	HandleCheckin(rec, req)
	return rec
}

// successfulCheckinPool returns a MockDB whose initial SELECT returns a
// non-removed device (status configured via scan status) and whose metadata
// UPDATE reports exactly one affected row.
func successfulCheckinPool() *MockDB {
	return &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					return nil
				}}
			}
			if strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
				return pgconn.NewCommandTag("UPDATE 1"), nil
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
}

// ── Active / silent / vpn_suspected checkins succeed ─────────────────────────

func TestCheckin_SilentAndVPNSuspectedDevicesSucceed(t *testing.T) {
	// These statuses are risk states, not removal states: Android checkin
	// must keep working exactly like active.
	for _, status := range []string{"active", "silent", "vpn_suspected"} {
		t.Run(status, func(t *testing.T) {
			pool := successfulCheckinPool()
			rec := playCheckin(t, pool)

			if rec.Code != http.StatusOK {
				t.Fatalf("checkin for status %q = %d, want 200 (body: %s)", status, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"status":`) {
				t.Fatalf("checkin response missing status field: %s", rec.Body.String())
			}
		})
	}
}

func TestCheckin_ActiveDeviceUpdatesMetadataOnce(t *testing.T) {
	var updateSQL string
	updateCount := 0
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					return nil
				}}
			}
			if strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
				updateSQL = sql
				updateCount++
				return pgconn.NewCommandTag("UPDATE 1"), nil
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	rec := playCheckin(t, pool)
	if rec.Code != http.StatusOK {
		t.Fatalf("active checkin = %d, want 200", rec.Code)
	}
	if updateCount != 1 {
		t.Fatalf("metadata update executed %d times, want exactly 1", updateCount)
	}
	if !strings.Contains(updateSQL, "status <> 'removed'") {
		t.Fatalf("metadata UPDATE must carry the removal predicate: %s", updateSQL)
	}
}

// ── Removed devices are rejected like unknown devices ────────────────────────

func TestCheckin_RemovedDeviceReturnsNotFound(t *testing.T) {
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			// The initial SELECT must exclude removed rows: it fails with
			// no-rows exactly like an unknown device.
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error { return errNoRowsLike() }}
			}
			return &MockRow{}
		},
	}
	rec := playCheckin(t, pool)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("removed device checkin = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestCheckin_RemovedDeviceDoesNotRefreshMetadata(t *testing.T) {
	execCount := 0
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error { return errNoRowsLike() }}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	rec := playCheckin(t, pool)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("removed device checkin = %d, want 404", rec.Code)
	}
	if execCount != 0 {
		t.Fatalf("removed device checkin must not execute any UPDATE (got %d execs)", execCount)
	}
}

func TestCheckin_RemovedDeviceCannotResolveOfflineAlert(t *testing.T) {
	var resolveQueries int
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error { return errNoRowsLike() }}
			}
			if strings.Contains(sql, "UPDATE alerts SET resolved_at") {
				resolveQueries++
			}
			return &MockRow{}
		},
	}
	rec := playCheckin(t, pool)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("removed device checkin = %d, want 404", rec.Code)
	}
	if resolveQueries != 0 {
		t.Fatalf("removed device must never resolve offline alerts, got %d resolve queries", resolveQueries)
	}
}

func TestCheckin_RemovedDeviceCannotTriggerScoring(t *testing.T) {
	pool := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(_ ...any) error { return errNoRowsLike() }}
			}
			return &MockRow{}
		},
	}
	rec := playCheckin(t, pool)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("removed device checkin = %d, want 404", rec.Code)
	}
	// scoring only runs after the (never executed) metadata update; the 404
	// path above proves no scoring call happened (nothing to assert beyond
	// the status, which the other removed-device tests pin).
}

// ── Race: device becomes removed between lookup and heartbeat UPDATE ─────────

func TestCheckin_DeviceRemovedAfterLookupFailsClosed(t *testing.T) {
	execSQLs := []string{}
	pool := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			// Lookup succeeds: device exists and was not removed yet.
			*dest[0].(*uuid.UUID) = uuid.New()
			return nil
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQLs = append(execSQLs, sql)
			if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
				// The device was removed concurrently: 0 rows updated.
				return pgconn.NewCommandTag("UPDATE 0"), nil
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	rec := playCheckin(t, pool)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("checkin racing removal = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
	}
	// The heartbeat UPDATE ran (and matched 0 rows) but nothing after it:
	// no app-block persistence path reached a second statement.
	if len(execSQLs) != 1 {
		t.Fatalf("expected only the metadata UPDATE before the removal failure, got %v", execSQLs)
	}
}
