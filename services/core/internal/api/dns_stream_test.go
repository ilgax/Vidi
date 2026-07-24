package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/gorilla/websocket"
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
