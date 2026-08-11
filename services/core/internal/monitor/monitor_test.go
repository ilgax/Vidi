package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"core/internal/db"
)

// ── envOr tests ───────────────────────────────────────────────────────────────

func TestEnvOr(t *testing.T) {
	t.Parallel()

	keyUnset := "TEST_ENV_KEY_123"
	if got := envOr(keyUnset, "default_val"); got != "default_val" {
		t.Errorf("envOr() unset = %q, want %q", got, "default_val")
	}

	keySet := "TEST_ENV_KEY_456"
	if err := os.Setenv(keySet, "custom_val"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(keySet) })
	if got := envOr(keySet, "default_val"); got != "custom_val" {
		t.Errorf("envOr() set = %q, want %q", got, "custom_val")
	}
}

func TestEnvOrEmptyString(t *testing.T) {
	t.Parallel()

	key := "TEST_ENV_KEY_EMPTY"
	if err := os.Setenv(key, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	if got := envOr(key, "fallback"); got != "fallback" {
		t.Errorf("envOr() with empty string = %q, want fallback", got)
	}
}

func TestEnvOrUnset(t *testing.T) {
	t.Parallel()

	key := "TEST_ENV_KEY_UNSET"
	_ = os.Unsetenv(key)

	if got := envOr(key, "sensible_default"); got != "sensible_default" {
		t.Errorf("envOr() = %q, want %q", got, "sensible_default")
	}
}

// ── pokeIOS / pokeDevice tests ────────────────────────────────────────────────

func TestPokeIOS(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/push/test-udid" && r.Method == http.MethodGet {
			user, password, ok := r.BasicAuth()
			if !ok || user != "nanomdm" || password != "push-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	oldUrl := nanomdmApiUrl
	oldKey := nanomdmApiKey
	nanomdmApiUrl = ts.URL
	nanomdmApiKey = "push-key"
	defer func() { nanomdmApiUrl = oldUrl; nanomdmApiKey = oldKey }()

	err := pokeIOS("test-udid")
	if err != nil {
		t.Errorf("pokeIOS failed: %v", err)
	}

	_ = pokeIOS("bad-udid")
	// Test network failure by closing the server
	ts.Close()
	err = pokeIOS("test-udid")
	if err == nil {
		t.Errorf("expected error when server is unreachable")
	}
}

func TestPokeDevice(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	oldUrl := nanomdmApiUrl
	nanomdmApiUrl = ts.URL
	defer func() { nanomdmApiUrl = oldUrl }()

	err := pokeDevice("test-udid", "ios", nil)
	if err != nil {
		t.Errorf("pokeDevice ios failed: %v", err)
	}

	token := "dummy-token"
	err = pokeDevice("test-udid", "android", &token)
	if err != nil {
		t.Errorf("pokeDevice android failed: %v", err)
	}

	err = pokeDevice("test-udid", "windows", nil)
	if err != nil {
		t.Errorf("pokeDevice unknown failed: %v", err)
	}
}

// ── mock primitives ───────────────────────────────────────────────────────────

// mockRow scans a single json.RawMessage value. Used by TestRunMonitorTask (maintenance ON).
type mockRow struct {
	val []byte
}

func (m *mockRow) Scan(dest ...any) error {
	*dest[0].(*json.RawMessage) = m.val
	return nil
}

// flexMockRow safely handles any scan destination by assigning zero values.
type flexMockRow struct{}

func (f *flexMockRow) Scan(_ ...any) error { return nil }

// ── MockRows — implements pgx.Rows for device scanning ────────────────────────

type deviceScanRow struct {
	id                    uuid.UUID
	udid                  string
	platform              string
	lastManagementCheckin *time.Time
	enrolledAt            time.Time
	pushToken             *string
	studentID             uuid.UUID
	status                string
}

type MockRows struct {
	rows    []deviceScanRow
	current int
	closed  bool
}

func (r *MockRows) Close()                                       { r.closed = true }
func (r *MockRows) Err() error                                   { return nil }
func (r *MockRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *MockRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *MockRows) RawValues() [][]byte                          { return nil }
func (r *MockRows) Conn() *pgx.Conn                              { return nil }
func (r *MockRows) Values() ([]any, error)                       { return nil, nil }

func (r *MockRows) Next() bool {
	if r.current >= len(r.rows) {
		return false
	}
	r.current++
	return true
}

func (r *MockRows) Scan(dest ...any) error {
	row := r.rows[r.current-1]
	if d, ok := dest[0].(*uuid.UUID); ok {
		*d = row.id
	}
	if d, ok := dest[1].(*string); ok {
		*d = row.udid
	}
	if d, ok := dest[2].(*string); ok {
		*d = row.platform
	}
	if d, ok := dest[3].(**time.Time); ok {
		*d = row.lastManagementCheckin
	}
	if d, ok := dest[4].(*time.Time); ok {
		*d = row.enrolledAt
	}
	if d, ok := dest[5].(**string); ok {
		*d = row.pushToken
	}
	if d, ok := dest[6].(*uuid.UUID); ok {
		*d = row.studentID
	}
	if d, ok := dest[7].(*string); ok {
		*d = row.status
	}
	return nil
}

// emptyRows is a pgx.Rows that immediately returns false from Next().
type emptyRows struct{}

func (e *emptyRows) Close()                                       {}
func (e *emptyRows) Err() error                                   { return nil }
func (e *emptyRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (e *emptyRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (e *emptyRows) RawValues() [][]byte                          { return nil }
func (e *emptyRows) Conn() *pgx.Conn                              { return nil }
func (e *emptyRows) Values() ([]any, error)                       { return nil, nil }
func (e *emptyRows) Next() bool                                   { return false }
func (e *emptyRows) Scan(_ ...any) error                          { return nil }

// ── mockDB variants ────────────────────────────────────────────────────────────

// mockDB — maintenance ON, used by original TestRunMonitorTask.
type mockDB struct{}

func (m *mockDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (m *mockDB) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	return nil, nil
}
func (m *mockDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	return &mockRow{val: json.RawMessage("true")}
}
func (m *mockDB) Ping(_ context.Context) error { return nil }
func (m *mockDB) Close()                       {}

// deviceScanDB — maintenance OFF, serves device rows then empty rows.
type deviceScanDB struct {
	deviceRows []deviceScanRow
	queryCalls atomic.Int32
}

func (m *deviceScanDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (m *deviceScanDB) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	n := m.queryCalls.Add(1)
	if n == 1 {
		return &MockRows{rows: m.deviceRows}, nil
	}
	return &emptyRows{}, nil
}
func (m *deviceScanDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	return &flexMockRow{}
}
func (m *deviceScanDB) Ping(_ context.Context) error { return nil }
func (m *deviceScanDB) Close()                       {}

// ── Tests ─────────────────────────────────────────────────────────────────────

// TestRunMonitorTask — original test; maintenance mode ON → early exit.
func TestRunMonitorTask(t *testing.T) {
	origPool := db.Pool
	db.Pool = &mockDB{}
	defer func() { db.Pool = origPool }()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runMonitorTask(ctx)
}

// TestRunMonitorTaskWithDevices exercises the main device scanning loop.
func TestRunMonitorTaskWithDevices(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	oldUrl := nanomdmApiUrl
	nanomdmApiUrl = ts.URL
	defer func() { nanomdmApiUrl = oldUrl }()

	now := time.Now()
	oldCheckin := now.Add(-45 * time.Minute)
	iosToken := "ios-push-token"

	rows := []deviceScanRow{
		{
			id: uuid.New(), udid: "00008110-001C2D113C42001E", platform: "ios",
			lastManagementCheckin: &now, enrolledAt: now, pushToken: &iosToken,
			studentID: uuid.New(), status: "active",
		},
		{
			id: uuid.New(), udid: "ios-device-with-text-udid", platform: "ios",
			lastManagementCheckin: &oldCheckin, enrolledAt: now, pushToken: &iosToken,
			studentID: uuid.New(), status: "active",
		},
		{
			id: uuid.New(), udid: "android-device-id", platform: "android",
			lastManagementCheckin: nil, enrolledAt: now, pushToken: nil,
			studentID: uuid.New(), status: "active",
		},
	}

	origPool := db.Pool
	db.Pool = &deviceScanDB{deviceRows: rows}
	defer func() { db.Pool = origPool }()

	runMonitorTask(context.Background())
}

// TestRunMonitorTaskQueryError covers the DB query-failure early-exit path.
func TestRunMonitorTaskQueryError(t *testing.T) {
	origPool := db.Pool
	db.Pool = &queryErrDB{}
	defer func() { db.Pool = origPool }()
	runMonitorTask(context.Background())
}

// TestRunMonitorTaskRowsErr covers the rows.Err() error-logging path.
func TestRunMonitorTaskRowsErr(t *testing.T) {
	origPool := db.Pool
	db.Pool = &rowsErrDB{}
	defer func() { db.Pool = origPool }()
	runMonitorTask(context.Background())
}

// TestStartContextCancel verifies Start() stops cleanly when context is cancelled.
func TestStartContextCancel(t *testing.T) {
	origPool := db.Pool
	db.Pool = &mockDB{}
	defer func() { db.Pool = origPool }()

	ctx, cancel := context.WithCancel(context.Background())
	Start(ctx)
	time.Sleep(50 * time.Millisecond)
	cancel()
	time.Sleep(50 * time.Millisecond)
}

// TestPokeDeviceAndroidNoToken verifies the nil push-token branch is a no-op.
func TestPokeDeviceAndroidNoToken(t *testing.T) {
	err := pokeDevice("test-udid", "android", nil)
	if err != nil {
		t.Errorf("pokeDevice android nil token: %v", err)
	}
}

// ── helpers for additional error-path tests ───────────────────────────────────
type queryErrDB struct{}

func (q *queryErrDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (q *queryErrDB) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	return nil, fmt.Errorf("simulated query error")
}
func (q *queryErrDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	return &strMockRow{val: "false"}
}
func (q *queryErrDB) Ping(_ context.Context) error { return nil }
func (q *queryErrDB) Close()                       {}

type rowsErrDB struct{}

func (r *rowsErrDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (r *rowsErrDB) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	return &errRows{}, nil
}
func (r *rowsErrDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	return &strMockRow{val: "false"}
}
func (r *rowsErrDB) Ping(_ context.Context) error { return nil }
func (r *rowsErrDB) Close()                       {}

type errRows struct{}

func (e *errRows) Close()                                       {}
func (e *errRows) Err() error                                   { return fmt.Errorf("simulated rows error") }
func (e *errRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (e *errRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (e *errRows) RawValues() [][]byte                          { return nil }
func (e *errRows) Conn() *pgx.Conn                              { return nil }
func (e *errRows) Values() ([]any, error)                       { return nil, nil }
func (e *errRows) Next() bool                                   { return false }
func (e *errRows) Scan(_ ...any) error                          { return nil }

type strMockRow struct{ val string }

func (s *strMockRow) Scan(dest ...any) error {
	if p, ok := dest[0].(*string); ok {
		*p = s.val
	}
	return nil
}

// ── regression: timeouts never remove devices ─────────────────────────────────

// offlineMonitorDB serves a single stale Android device and captures every
// Exec. Devices served have no management contact for 49h and no DNS
// activity (3h ago).
type offlineMonitorDB struct {
	execSQLs []string
	queries  int
}

func (m *offlineMonitorDB) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	m.execSQLs = append(m.execSQLs, sql)
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (m *offlineMonitorDB) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	m.queries++
	if m.queries > 1 {
		// No schedules -> always monitored.
		return &emptyRows{}, nil
	}
	staleContact := time.Now().Add(-49 * time.Hour)
	udid := "stale-android"
	token := "tok"
	return &MockRows{rows: []deviceScanRow{{
		id: uuid.New(), udid: udid, platform: "android",
		lastManagementCheckin: &staleContact, enrolledAt: time.Now().Add(-100 * 24 * time.Hour),
		pushToken: &token,
		studentID: uuid.New(), status: "active",
	}}}, nil
}

func (m *offlineMonitorDB) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	switch {
	case strings.Contains(sql, "system_settings"): // maintenance mode off
		return &mockRow{val: json.RawMessage("false")}
	case strings.Contains(sql, "INSERT INTO alerts"): // offline/silent alert dedup: no-op
		return &rowNoRows{}
	case strings.Contains(sql, "UPDATE alerts SET resolved_at"):
		return &rowNoRows{}
	case strings.Contains(sql, "last_dns_at"): // silent (3h stale)
		return &scanTimeSlow{}
	case strings.Contains(sql, "SELECT platform, management_ready_at, enrolled_at"):
		return &scanAndroidOld{}
	case strings.Contains(sql, "count(*)"): // no prior alerts
		return &scanZero{}
	default:
		return &flexMockRow{}
	}
}
func (m *offlineMonitorDB) Ping(_ context.Context) error { return nil }
func (m *offlineMonitorDB) Close()                       {}

type rowNoRows struct{}

func (r *rowNoRows) Scan(_ ...any) error { return pgx.ErrNoRows }

type scanTimeSlow struct{}

func (s *scanTimeSlow) Scan(dest ...any) error {
	lastDNS := time.Now().Add(-3 * time.Hour)
	*dest[0].(**time.Time) = &lastDNS
	*dest[1].(*bool) = false
	return nil
}

type scanAndroidOld struct{}

func (s *scanAndroidOld) Scan(dest ...any) error {
	*dest[0].(*string) = "android"
	*dest[2].(*time.Time) = time.Now().Add(-3 * time.Hour)
	return nil
}

type scanZero struct{}

func (s *scanZero) Scan(dest ...any) error {
	*dest[0].(*int) = 0
	return nil
}

// TestRunMonitorTask_OfflineNeverRemoves verifies the monitor's new
// behavior: a device without management contact for 49h gets offline/DNS
// signals but is NEVER marked removed by a timeout.
func TestRunMonitorTask_OfflineNeverRemoves(t *testing.T) {
	old := db.Pool
	mock := &offlineMonitorDB{}
	db.Pool = mock
	defer func() { db.Pool = old }()

	runMonitorTask(context.Background())

	for _, sql := range mock.execSQLs {
		if strings.Contains(sql, "'removed'") {
			t.Fatalf("timeout-based removal must never fire; got SQL: %s", sql)
		}
	}
}
