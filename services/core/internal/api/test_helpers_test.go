package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ── Test helpers ─────────────────────────────────────────────────────────────

func bodyFromString(s string) io.Reader {
	return bytes.NewReader([]byte(s))
}

func newTestWSServer() (*httptest.Server, string) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(websocket.TextMessage, msg)
		}
	}))
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	return server, wsURL
}

func dialTestWS(wsURL string) (*websocket.Conn, error) {
	c, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	return c, err
}

func closeConn(conn *websocket.Conn) {
	_ = conn.Close()
}

// ── Mock DB ──────────────────────────────────────────────────────────────────

type SimpleError struct{ msg string }

func (e *SimpleError) Error() string { return e.msg }

type MockRow struct {
	ScanFunc func(dest ...any) error
}

func (m *MockRow) Scan(dest ...any) error {
	if m.ScanFunc != nil {
		return m.ScanFunc(dest...)
	}
	return nil
}

type MockRows struct {
	data    [][]any
	current int
}

func (m *MockRows) Close()                                       {}
func (m *MockRows) Err() error                                   { return nil }
func (m *MockRows) CommandTag() pgconn.CommandTag                { return pgconn.NewCommandTag("SELECT 0") }
func (m *MockRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (m *MockRows) Next() bool {
	if m.data == nil || m.current >= len(m.data) {
		return false
	}
	m.current++
	return true
}
func (m *MockRows) Scan(dest ...any) error {
	if m.data == nil || m.current-1 >= len(m.data) {
		return nil
	}
	row := m.data[m.current-1]
	for i, v := range row {
		if i >= len(dest) {
			break
		}
		switch d := dest[i].(type) {
		case *string:
			*d = v.(string)
		case *int:
			*d = v.(int)
		case *bool:
			*d = v.(bool)
		}
	}
	return nil
}
func (m *MockRows) Values() ([]any, error) { return nil, nil }
func (m *MockRows) RawValues() [][]byte    { return nil }
func (m *MockRows) Conn() *pgx.Conn        { return nil }

type MockDB struct {
	ExecFunc        func(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	QueryFunc       func(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRowFunc    func(ctx context.Context, sql string, args ...any) pgx.Row
	PingFunc        func(ctx context.Context) error
	queryRowScanFn  func(dest ...any) error
	queryRowScanFns []func(dest ...any) error
	queryRowNext    int
}

func (m *MockDB) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	if m.ExecFunc != nil {
		return m.ExecFunc(ctx, sql, arguments...)
	}
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (m *MockDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if m.QueryFunc != nil {
		return m.QueryFunc(ctx, sql, args...)
	}
	return &MockRows{}, nil
}

func (m *MockDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if m.QueryRowFunc != nil {
		return m.QueryRowFunc(ctx, sql, args...)
	}
	// Older scripted fixtures have no developer desired-state row. Keep that
	// explicit default separate from their ordered domain query responses.
	if strings.Contains(sql, "FROM dev_device_state") {
		return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
	}
	if len(m.queryRowScanFns) > 0 && m.queryRowNext < len(m.queryRowScanFns) {
		fn := m.queryRowScanFns[m.queryRowNext]
		m.queryRowNext++
		return &MockRow{ScanFunc: fn}
	}
	if m.queryRowScanFn != nil {
		return &MockRow{ScanFunc: m.queryRowScanFn}
	}
	return &MockRow{}
}

func (m *MockDB) Ping(ctx context.Context) error {
	if m.PingFunc != nil {
		return m.PingFunc(ctx)
	}
	return nil
}
func (m *MockDB) Close() {}
