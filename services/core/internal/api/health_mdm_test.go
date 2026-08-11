package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestHandleHealth_DBOK(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		PingFunc: func(_ context.Context) error { return nil },
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	w := httptest.NewRecorder()
	HandleHealth(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
}

func TestHandleHealth_DBDown(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		PingFunc: func(_ context.Context) error { return &SimpleError{msg: "connection refused"} },
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	w := httptest.NewRecorder()
	HandleHealth(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", w.Code)
	}
}

func TestHandleTokenUpdate(t *testing.T) {
	var execCalled atomic.Bool
	old := db.Pool
	oldWait := waitForWebClipRetry
	oldEnsure := ensureWebClipInstalledFunc
	webClipStarted := make(chan struct{}, 1)
	webClipDone := make(chan struct{}, 1)
	waitForWebClipRetry = func(_ context.Context, _ time.Duration) error {
		select {
		case webClipStarted <- struct{}{}:
		default:
		}
		return nil
	}
	ensureWebClipInstalledFunc = func(context.Context, uuid.UUID, string) error {
		webClipDone <- struct{}{}
		return nil
	}
	defer func() {
		waitForWebClipRetry = oldWait
		ensureWebClipInstalledFunc = oldEnsure
	}()
	var queryCount atomic.Int32
	// The web clip insurance path also enqueues; stub NanoMDM to a fake server.
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = "http://127.0.0.1:1"
	defer func() { nanomdmApiUrl = oldURL }()
	oldKey := nanomdmApiKey
	nanomdmApiKey = "test-key"
	defer func() { nanomdmApiKey = oldKey }()

	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execCalled.Store(true)
			if strings.Contains(sql, "UPDATE devices SET last_checkin") &&
				(!strings.Contains(sql, "management_ready_at") || !strings.Contains(sql, "COALESCE(management_ready_at")) {
				t.Errorf("TokenUpdate must set management readiness once for iOS: %s", sql)
			}
			if !strings.Contains(sql, "UPDATE devices SET last_checkin") && !strings.Contains(sql, "INSERT INTO mdm_commands") &&
				!strings.Contains(sql, "UPDATE mdm_commands") && !strings.Contains(sql, "repair_tokens") &&
				!strings.Contains(sql, "pg_advisory_xact_lock") {
				t.Errorf("unexpected SQL: %s", sql)
			}
			if strings.Contains(sql, "INSERT INTO mdm_commands") {
				return pgconn.NewCommandTag("INSERT 0 1"), nil
			}
			if strings.Contains(sql, "UPDATE mdm_commands") {
				return pgconn.NewCommandTag("UPDATE 1"), nil
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			queryCount.Add(1)
			if strings.Contains(sql, "SELECT EXISTS") {
				// pendingCommandExists sees no in-flight install.
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(sql, "FROM devices WHERE udid") {
					*dest[0].(*uuid.UUID) = uuid.New()
					*dest[1].(*string) = "active"
					*dest[2].(*string) = "ios"
				}
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	if err := handleTokenUpdate(context.Background(), "test-udid"); err != nil {
		t.Fatalf("handleTokenUpdate returned an error: %v", err)
	}
	select {
	case <-webClipStarted:
	case <-time.After(time.Second):
		t.Error("TokenUpdate should start bounded Web Clip reconciliation")
	}
	select {
	case <-webClipDone:
	case <-time.After(time.Second):
		t.Error("TokenUpdate Web Clip reconciliation did not complete")
	}
	if !execCalled.Load() {
		t.Error("handleTokenUpdate should exec an UPDATE")
	}
	if queryCount.Load() < 1 {
		t.Error("handleTokenUpdate should resolve the device id first")
	}
}

func TestHandleTokenUpdate_DBError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "db error"}
		},
	}
	defer func() { db.Pool = old }()

	if err := handleTokenUpdate(context.Background(), "test-udid"); err == nil {
		t.Fatal("handleTokenUpdate should return the database error")
	}
}

func TestHandleConnect_DeviceNotFound(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	if _, err := handleConnect(context.Background(), "unknown-udid"); err == nil {
		t.Fatal("handleConnect should return an error for an unknown device")
	}
}

func TestHandleConnect_NoForwardedIP(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	queryCount := 0
	oldReconcile := iosPostEnrollmentReconcileFunc
	reconcileDone := make(chan struct{})
	iosPostEnrollmentReconcileFunc = func(context.Context, uuid.UUID, string, string) {
		close(reconcileDone)
	}
	defer func() { iosPostEnrollmentReconcileFunc = oldReconcile }()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			queryCount++
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(sql, "SELECT id, student_id, platform, status") {
					*dest[0].(*uuid.UUID) = devID
					*dest[1].(*uuid.UUID) = stuID
					*dest[2].(*string) = "ios"
					*dest[3].(*string) = "active"
				}
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	if _, err := handleConnect(context.Background(), "test-udid"); err != nil {
		t.Fatalf("handleConnect returned an error without a forwarded IP: %v", err)
	}
	select {
	case <-reconcileDone:
	case <-time.After(time.Second):
		t.Fatal("Connect should schedule post-enrollment reconciliation")
	}
}

func TestHandleCheckOut_Success(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	teacherID := uuid.New()
	queryCount := 0
	execCount := 0
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			queryCount++
			return &MockRow{ScanFunc: func(dest ...any) error {
				switch {
				case strings.Contains(sql, "SELECT id, student_id FROM devices"):
					*dest[0].(*uuid.UUID) = devID
					*dest[1].(*uuid.UUID) = stuID
				case strings.Contains(sql, "SELECT u.id, u.fcm_token"):
					// BroadcastAlert teacher lookup
					*dest[0].(*uuid.UUID) = teacherID
					*dest[1].(**string) = nil // no FCM token
				default:
					return &SimpleError{msg: "unexpected query: " + sql}
				}
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	if err := handleCheckOut(context.Background(), "test-udid"); err != nil {
		t.Fatalf("handleCheckOut returned an error: %v", err)
	}
	if queryCount < 1 {
		t.Errorf("expected at least 1 QueryRow, got %d", queryCount)
	}
	if execCount != 2 { // status update + alert insert
		t.Errorf("expected 2 Execs, got %d", execCount)
	}
}

func TestHandleCheckOut_DeviceNotFound(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	if err := handleCheckOut(context.Background(), "unknown-udid"); err == nil {
		t.Fatal("handleCheckOut should return an error for an unknown device")
	}
}

func TestExtractCN_BadPEM(t *testing.T) {
	_, err := extractCN("not a pem")
	if err == nil {
		t.Error("expected error for bad PEM")
	}
}

func TestExtractCN_ValidCert(t *testing.T) {
	devID := uuid.New()
	certPEM := identityCertFor(t, devID)
	cn, err := extractCN(certPEM)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cn != devID.String() {
		t.Errorf("expected CN %s, got %s", devID.String(), cn)
	}
}
