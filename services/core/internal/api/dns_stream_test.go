package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestDnsStreamAcknowledgesOnlyPersistedLogs(t *testing.T) {
	oldKey := dnsApiKey
	dnsApiKey = "stream-secret"
	defer func() { dnsApiKey = oldKey }()

	origPool := db.Pool
	db.Pool = &MockDB{}
	defer func() { db.Pool = origPool }()

	server := httptest.NewServer(http.HandlerFunc(HandleDnsStream))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(conn)

	if err := conn.WriteJSON(map[string]string{"api_key": "stream-secret"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{
		"message_id": "persisted-1",
		"device_id":  "c64ec066-3df5-4082-8bb9-8a016a4772f1",
		"domain":     "example.com",
		"blocked":    false,
	}); err != nil {
		t.Fatal(err)
	}
	var persisted dnsStreamAck
	if err := conn.ReadJSON(&persisted); err != nil {
		t.Fatal(err)
	}
	if !persisted.OK || persisted.MessageID != "persisted-1" {
		t.Fatalf("unexpected persistence ack: %+v", persisted)
	}

	if err := conn.WriteJSON(map[string]any{
		"message_id": "rejected-1",
		"device_id":  "not-a-uuid",
		"domain":     "example.com",
	}); err != nil {
		t.Fatal(err)
	}
	var rejected dnsStreamAck
	if err := conn.ReadJSON(&rejected); err != nil {
		t.Fatal(err)
	}
	if rejected.OK || rejected.MessageID != "rejected-1" {
		t.Fatalf("unexpected rejection ack: %+v", rejected)
	}
}

func TestDnsStreamCarriesForwardedPublicIPToPersistence(t *testing.T) {
	oldKey := dnsApiKey
	dnsApiKey = "stream-secret"
	defer func() { dnsApiKey = oldKey }()

	deviceID := uuid.New()
	studentID := uuid.New()
	capturedIP := ""
	origPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT student_id FROM devices") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = studentID
					return nil
				}}
			}
			if strings.Contains(sql, "WITH claimed AS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*int) = 42
					*dest[1].(*time.Time) = time.Now().UTC()
					return nil
				}}
			}
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices SET last_checkin = $1, last_ip") {
				if ip, ok := args[1].(string); ok {
					capturedIP = ip
				}
			}
			if strings.Contains(sql, "UPDATE devices SET last_asn") {
				return pgconn.NewCommandTag("UPDATE 1"), nil
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = origPool }()

	server := httptest.NewServer(http.HandlerFunc(HandleDnsStream))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(conn)

	if err := conn.WriteJSON(map[string]string{"api_key": "stream-secret"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{
		"message_id": "ip-carried-1",
		"device_id":  deviceID.String(),
		"domain":     "example.com",
		"blocked":    false,
		"ip":         "176.234.202.218",
	}); err != nil {
		t.Fatal(err)
	}

	var persisted dnsStreamAck
	if err := conn.ReadJSON(&persisted); err != nil {
		t.Fatal(err)
	}
	if !persisted.OK || persisted.MessageID != "ip-carried-1" {
		t.Fatalf("unexpected persistence ack: %+v", persisted)
	}
	if capturedIP != "176.234.202.218" {
		t.Fatalf("public IP did not survive the DNS stream: captured last_ip = %q", capturedIP)
	}
}
