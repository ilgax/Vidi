package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"vidi-core/internal/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type MockRow struct {
	ScanFunc func(dest ...any) error
}

func (m *MockRow) Scan(dest ...any) error {
	if m.ScanFunc != nil {
		return m.ScanFunc(dest...)
	}
	return nil
}

type MockDB struct {
	ExecFunc     func(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	QueryFunc    func(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRowFunc func(ctx context.Context, sql string, args ...any) pgx.Row
}

func (m *MockDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (m *MockDB) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	return nil, nil
}

func (m *MockDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	return &MockRow{}
}

func (m *MockDB) Ping(_ context.Context) error { return nil }
func (m *MockDB) Close()                       {}

func TestHandleDnsLog_Success(t *testing.T) {
	mock := &MockDB{}
	db.Pool = mock
	oldKey := dnsApiKey
	dnsApiKey = ""
	defer func() { dnsApiKey = oldKey }()

	reqBody := DnsLogRequest{
		DeviceID: "c64ec066-3df5-4082-8bb9-8a016a4772f1",
		Domain:   "google.com",
		Blocked:  false,
		IP:       "1.2.3.4",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/dns/log", bytes.NewReader(body))
	w := httptest.NewRecorder()

	HandleDnsLog(w, req)

	if w.Code != http.StatusCreated {
		t.Errorf("expected status 201, got %d", w.Code)
	}
}

func TestHandleDnsLog_InvalidDeviceID(t *testing.T) {
	mock := &MockDB{}
	db.Pool = mock
	oldKey := dnsApiKey
	dnsApiKey = ""
	defer func() { dnsApiKey = oldKey }()

	reqBody := DnsLogRequest{
		DeviceID: "not-a-uuid",
		Domain:   "google.com",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/dns/log", bytes.NewReader(body))
	w := httptest.NewRecorder()

	HandleDnsLog(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleDnsLog_Unauthorized(t *testing.T) {
	oldKey := dnsApiKey
	dnsApiKey = "secret"
	defer func() { dnsApiKey = oldKey }()

	reqBody := DnsLogRequest{
		DeviceID: "c64ec066-3df5-4082-8bb9-8a016a4772f1",
		Domain:   "google.com",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/dns/log", bytes.NewReader(body))
	// No header
	w := httptest.NewRecorder()

	HandleDnsLog(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", w.Code)
	}
}

func TestHandleHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()

	HandleHealth(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
	if w.Body.String() != "ok" {
		t.Errorf("expected body 'ok', got %q", w.Body.String())
	}
}
