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
)

func TestNewHub(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	if hub == nil {
		t.Fatal("NewHub returned nil")
	}
	if hub.clients == nil {
		t.Fatal("hub.clients map is nil")
	}
}

func TestCheckWSOriginUsesBothConfiguredProductionOrigins(t *testing.T) {
	t.Setenv(
		"WS_ALLOWED_ORIGINS",
		"https://vidi.example.com,https://panel.example.com",
	)

	tests := []struct {
		name   string
		origin string
		want   bool
	}{
		{name: "canonical vidi", origin: "https://vidi.example.com", want: true},
		{name: "personalized panel", origin: "https://panel.example.com", want: true},
		{name: "localhost is not production", origin: "http://localhost:5173", want: false},
		{name: "unrelated origin is rejected", origin: "https://legacy.invalid", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
			req.Header.Set("Origin", tt.origin)
			if got := checkWSOrigin(req); got != tt.want {
				t.Fatalf("checkWSOrigin(%q) = %v, want %v", tt.origin, got, tt.want)
			}
		})
	}
}

func TestV193CheckWSOriginRequiresExplicitDevelopmentOverride(t *testing.T) {
	t.Setenv("WS_ALLOWED_ORIGINS", "")
	req := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	if checkWSOrigin(req) {
		t.Fatal("checkWSOrigin accepted localhost without an explicit allow-list")
	}

	t.Setenv("WS_ALLOWED_ORIGINS", "http://localhost:5173,http://127.0.0.1:5173")
	if !checkWSOrigin(req) {
		t.Fatal("checkWSOrigin rejected the explicit development allow-list")
	}
}

func TestHubRegister(t *testing.T) {
	t.Parallel()
	server, wsURL := newTestWSServer()
	defer server.Close()

	hub := NewHub()

	conn, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn)

	hub.Register(&Client{Hub: hub, Conn: conn, TeacherID: "teacher-1", send: make(chan []byte, 64)})

	hub.mu.Lock()
	count := len(hub.clients["teacher-1"])
	hub.mu.Unlock()
	if count != 1 {
		t.Fatalf("expected 1 client, got %d", count)
	}
}

func TestHubRegisterMultiple(t *testing.T) {
	t.Parallel()
	server, wsURL := newTestWSServer()
	defer server.Close()

	hub := NewHub()

	conn1, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn1)
	conn2, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn2)

	hub.Register(&Client{Hub: hub, Conn: conn1, TeacherID: "teacher-1", send: make(chan []byte, 64)})
	hub.Register(&Client{Hub: hub, Conn: conn2, TeacherID: "teacher-1", send: make(chan []byte, 64)})

	hub.mu.Lock()
	count := len(hub.clients["teacher-1"])
	hub.mu.Unlock()
	if count != 2 {
		t.Fatalf("expected 2 clients, got %d", count)
	}
}

func TestHubUnregister(t *testing.T) {
	t.Parallel()
	server, wsURL := newTestWSServer()
	defer server.Close()

	hub := NewHub()

	conn1, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn1)
	conn2, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn2)

	c1 := &Client{Hub: hub, Conn: conn1, TeacherID: "teacher-1", send: make(chan []byte, 64)}
	c2 := &Client{Hub: hub, Conn: conn2, TeacherID: "teacher-1", send: make(chan []byte, 64)}
	hub.Register(c1)
	hub.Register(c2)
	hub.Unregister(c1)

	hub.mu.Lock()
	count := len(hub.clients["teacher-1"])
	remaining := hub.clients["teacher-1"][0]
	hub.mu.Unlock()

	if count != 1 {
		t.Fatalf("expected 1 client after unregister, got %d", count)
	}
	if remaining != c2 {
		t.Error("wrong client remained after unregister")
	}
}

func TestHubUnregisterLastDeletesKey(t *testing.T) {
	t.Parallel()
	server, wsURL := newTestWSServer()
	defer server.Close()

	hub := NewHub()

	conn, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn)

	c := &Client{Hub: hub, Conn: conn, TeacherID: "teacher-1", send: make(chan []byte, 64)}
	hub.Register(c)
	hub.Unregister(c)

	hub.mu.Lock()
	defer hub.mu.Unlock()
	if _, ok := hub.clients["teacher-1"]; ok {
		t.Error("expected teacher key to be deleted after last client unregistered")
	}
}

func TestHubBroadcastDeliversMessage(t *testing.T) {
	t.Parallel()
	server, wsURL := newTestWSServer()
	defer server.Close()

	hub := NewHub()

	conn, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn)

	c := &Client{Hub: hub, Conn: conn, TeacherID: "teacher-1", send: make(chan []byte, 64)}
	hub.Register(c)
	go c.writePump()

	hub.Broadcast("teacher-1", []byte(`{"type":"test","msg":"hello"}`))

	msgType, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatal("expected to read broadcast message:", err)
	}
	if msgType != websocket.TextMessage {
		t.Errorf("expected TextMessage, got %d", msgType)
	}
	if string(msg) != `{"type":"test","msg":"hello"}` {
		t.Errorf("unexpected message: %s", string(msg))
	}
}

func TestHubBroadcastWrongTeacher(t *testing.T) {
	t.Parallel()
	server, wsURL := newTestWSServer()
	defer server.Close()

	hub := NewHub()

	conn, err := dialTestWS(wsURL)
	if err != nil {
		t.Fatal("dial:", err)
	}
	defer closeConn(conn)

	hub.Register(&Client{Hub: hub, Conn: conn, TeacherID: "teacher-2", send: make(chan []byte, 64)})

	hub.Broadcast("teacher-1", []byte(`{"type":"test"}`))
}

func TestHubBroadcastEmptyClients(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	hub.Broadcast("teacher-1", []byte(`{"type":"test"}`))
}

func TestHandleWebSocketRejectsURLCredentials(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/ws?token=secret", nil)
	w := httptest.NewRecorder()

	HandleWebSocket(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleWebSocketAuthenticatesFromFirstFrame(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	teacherID := uuid.New()
	origPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*bool) = true
				*dest[1].(*string) = "teacher"
				*dest[2].(*int) = 3
				return nil
			}}
		},
	}
	defer func() { db.Pool = origPool }()

	server := httptest.NewServer(http.HandlerFunc(HandleWebSocket))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(conn)

	if err := conn.WriteJSON(wsAuthFrame{
		Type:  "auth",
		Token: makeJWTWithVersion(t, teacherID, "test-secret", 3),
	}); err != nil {
		t.Fatal(err)
	}
	var response map[string]string
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	if response["type"] != "auth_ok" {
		t.Fatalf("unexpected auth response: %v", response)
	}
}

func TestHandleWebSocketRegistersDevAsImpersonatedTeacher(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	devID := uuid.New()
	teacherID := uuid.New()
	origPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, _ string, args ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				switch len(dest) {
				case 3:
					*dest[0].(*bool) = true
					*dest[1].(*string) = "dev"
					*dest[2].(*int) = 4
				case 2:
					if args[0] != teacherID {
						t.Fatalf("target query used %v, want %v", args[0], teacherID)
					}
					*dest[0].(*bool) = true
					*dest[1].(*string) = "teacher"
				default:
					t.Fatalf("unexpected scan destination count: %d", len(dest))
				}
				return nil
			}}
		},
	}
	defer func() { db.Pool = origPool }()

	server := httptest.NewServer(http.HandlerFunc(HandleWebSocket))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(conn)

	if err := conn.WriteJSON(wsAuthFrame{
		Type:          "auth",
		Token:         makeJWTWithVersion(t, devID, "test-secret", 4),
		ImpersonateID: teacherID.String(),
	}); err != nil {
		t.Fatal(err)
	}
	var response map[string]string
	if err := conn.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	if response["type"] != "auth_ok" {
		t.Fatalf("unexpected auth response: %v", response)
	}

	GlobalHub.mu.Lock()
	registered := len(GlobalHub.clients[teacherID.String()])
	GlobalHub.mu.Unlock()
	if registered != 1 {
		t.Fatalf("impersonated teacher has %d registered clients, want 1", registered)
	}
}

func TestWSSessionInvalidReason(t *testing.T) {
	actor := uuid.New()
	target := uuid.New()
	now := time.Now()
	identity := validatedJWT{UserID: actor, AuthVersion: 2, ExpiresAt: now.Add(time.Hour)}
	type user struct {
		active  bool
		role    string
		version int
	}
	check := func(actorRow, targetRow user, identity validatedJWT, role string, teacher uuid.UUID) string {
		t.Helper()
		origPool := db.Pool
		defer func() { db.Pool = origPool }()
		db.Pool = &MockDB{
			QueryRowFunc: func(_ context.Context, _ string, args ...any) pgx.Row {
				return &MockRow{ScanFunc: func(dest ...any) error {
					row := actorRow
					if args[0] == target {
						row = targetRow
					}
					*dest[0].(*bool) = row.active
					*dest[1].(*string) = row.role
					if len(dest) == 3 {
						*dest[2].(*int) = row.version
					}
					return nil
				}}
			},
		}
		return wsSessionInvalidReason(context.Background(), identity, role, teacher, now)
	}

	teacher := user{true, "teacher", 2}
	dev := user{true, "dev", 2}
	if reason := check(teacher, user{}, identity, "teacher", actor); reason != "" {
		t.Fatalf("valid teacher session rejected: %s", reason)
	}
	if reason := check(dev, teacher, identity, "dev", target); reason != "" {
		t.Fatalf("valid impersonation rejected: %s", reason)
	}
	expired := identity
	expired.ExpiresAt = now
	if check(teacher, user{}, expired, "teacher", actor) == "" {
		t.Fatal("expired session token kept the socket open")
	}
	if check(user{true, "dev", 3}, user{}, identity, "dev", actor) == "" {
		t.Fatal("stale auth version kept the socket open")
	}
	if check(user{false, "teacher", 2}, user{}, identity, "teacher", actor) == "" {
		t.Fatal("inactive actor kept the socket open")
	}
	if check(user{true, "teacher", 2}, teacher, identity, "dev", target) == "" {
		t.Fatal("a developer demoted to teacher kept impersonating")
	}
	if check(dev, user{false, "teacher", 0}, identity, "dev", target) == "" {
		t.Fatal("inactive impersonation target kept the socket open")
	}
}

func TestHandleInternalBroadcast_V122OK(t *testing.T) {
	origKey := internalApiKey
	internalApiKey = "test-internal-key"
	defer func() { internalApiKey = origKey }()

	req := httptest.NewRequest(http.MethodPost, "/internal/broadcast",
		bodyFromString(`{"teacher_id":"teacher-1","payload":{"type":"test"}}`))
	req.Header.Set("X-Internal-Key", "test-internal-key")
	w := httptest.NewRecorder()

	HandleInternalBroadcast(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
}

func TestHandleInternalBroadcast_V122BadJSON(t *testing.T) {
	origKey := internalApiKey
	internalApiKey = "test-internal-key"
	defer func() { internalApiKey = origKey }()

	req := httptest.NewRequest(http.MethodPost, "/internal/broadcast",
		bodyFromString("not json"))
	req.Header.Set("X-Internal-Key", "test-internal-key")
	w := httptest.NewRecorder()

	HandleInternalBroadcast(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHubRegisterConnectionLimit(t *testing.T) {
	t.Parallel()
	server, wsURL := newTestWSServer()
	defer server.Close()

	hub := NewHub()

	// Connect up to the limit
	for i := 0; i < maxWSConnsPerTeacher(); i++ {
		conn, err := dialTestWS(wsURL)
		if err != nil {
			t.Fatal("dial:", err)
		}
		defer closeConn(conn)
		hub.Register(&Client{Hub: hub, Conn: conn, TeacherID: "teacher-limit", send: make(chan []byte, 64)})
	}

	if hub.TryRegister(&Client{Hub: hub, TeacherID: "teacher-limit", send: make(chan []byte, 64)}) {
		t.Error("expected TryRegister to be false at limit")
	}
}

func TestHubBroadcastNonBlocking(t *testing.T) {
	t.Parallel()
	hub := NewHub()

	// Create a client with a small send channel
	c := &Client{Hub: hub, TeacherID: "teacher-1", send: make(chan []byte, 1)}
	hub.Register(c)

	// Broadcast 5 messages, send channel has cap 1, should not block
	for i := 0; i < 5; i++ {
		hub.Broadcast("teacher-1", []byte("test"))
	}

	// Should have exactly 1 message in channel
	if len(c.send) != 1 {
		t.Errorf("expected 1 message in channel, got %d", len(c.send))
	}
}
