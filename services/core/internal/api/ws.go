package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"core/internal/db"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

var maxWSConnsPerTeacher = envInt("MAX_WS_CONNS_PER_TEACHER", 5)

var upgrader = websocket.Upgrader{
	CheckOrigin:     checkWSOrigin,
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

// checkWSOrigin validates the WebSocket Origin header against configured
// allowed origins. Falls back to allowing localhost for development.
func checkWSOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // Non-browser clients (e.g. curl) don't send Origin
	}
	origin = strings.TrimRight(origin, "/")

	allowed := strings.Split(os.Getenv("WS_ALLOWED_ORIGINS"), ",")
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a != "" && strings.TrimRight(a, "/") == origin {
			return true
		}
	}

	// Allow localhost for development
	for _, dev := range []string{"http://localhost:5173", "http://127.0.0.1:5173"} {
		if origin == dev {
			return true
		}
	}

	slog.Warn("ws: origin rejected", "origin", origin)
	return false
}

type Client struct {
	Hub       *Hub
	Conn      *websocket.Conn
	TeacherID string
	send      chan []byte
}

type Hub struct {
	clients map[string][]*Client // teacher_id -> clients
	mu      sync.RWMutex
}

func NewHub() *Hub {
	return &Hub{
		clients: make(map[string][]*Client),
	}
}

var GlobalHub = NewHub()

// TryRegister atomically checks the per-teacher connection limit and registers
// the client if room is available. Returns false if the limit would be exceeded.
// This replaces the separate AllowConnect+Register pair which had a TOCTOU race.
func (h *Hub) TryRegister(c *Client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients[c.TeacherID]) >= maxWSConnsPerTeacher {
		return false
	}
	h.clients[c.TeacherID] = append(h.clients[c.TeacherID], c)
	slog.Info("ws client registered", "teacher_id", c.TeacherID, "total_clients", len(h.clients[c.TeacherID]))
	return true
}

func (h *Hub) Register(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[c.TeacherID] = append(h.clients[c.TeacherID], c)
	slog.Info("ws client registered", "teacher_id", c.TeacherID, "total_clients", len(h.clients[c.TeacherID]))
}

func (h *Hub) Unregister(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	clients := h.clients[c.TeacherID]
	for i, client := range clients {
		if client == c {
			h.clients[c.TeacherID] = append(clients[:i], clients[i+1:]...)
			clients[len(clients)-1] = nil
			if c.send != nil {
				close(c.send)
			}
			break
		}
	}
	if len(h.clients[c.TeacherID]) == 0 {
		delete(h.clients, c.TeacherID)
	}
	slog.Info("ws client unregistered", "teacher_id", c.TeacherID)
}

func (h *Hub) Broadcast(teacherID string, message []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if clients, ok := h.clients[teacherID]; ok {
		for _, c := range clients {
			select {
			case c.send <- message:
			default:
				slog.Warn("ws broadcast dropped (slow client)", "teacher_id", teacherID)
			}
		}
	}
}

func (c *Client) writePump() {
	defer func() {
		_ = c.Conn.Close()
	}()
	for message := range c.send {
		err := c.Conn.WriteMessage(websocket.TextMessage, message)
		if err != nil {
			slog.Error("ws write failed", "err", err, "teacher_id", c.TeacherID)
			return
		}
	}
}

func HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	tokenString := r.URL.Query().Get("token")
	if tokenString == "" {
		http.Error(w, "missing token", http.StatusUnauthorized)
		return
	}

	teacherID, err := validateJWToken(tokenString)
	if err != nil {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	// Verify the teacher account is still active. A JWT remains valid until
	// expiry (up to 8h), so we must check the DB to catch deactivated accounts.
	var isActive bool
	var role string
	if err := db.Pool.QueryRow(r.Context(),
		"SELECT is_active, role FROM users WHERE id = $1", teacherID,
	).Scan(&isActive, &role); err != nil || !isActive {
		http.Error(w, "account inactive or not found", http.StatusUnauthorized)
		return
	}
	if role != "teacher" && role != "dev" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("ws upgrade failed", "err", err)
		return
	}
	conn.SetReadLimit(1024 * 1024)

	client := &Client{Hub: GlobalHub, Conn: conn, TeacherID: teacherID.String(), send: make(chan []byte, 64)}
	if !GlobalHub.TryRegister(client) {
		_ = conn.Close()
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}

	go client.writePump()

	defer func() {
		GlobalHub.Unregister(client)
		_ = conn.Close()
	}()

	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				var isActive bool
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				if err := db.Pool.QueryRow(ctx, "SELECT is_active FROM users WHERE id = $1", teacherID).Scan(&isActive); err != nil || !isActive {
					cancel()
					slog.Info("ws closing: teacher account deactivated", "teacher_id", teacherID)
					_ = conn.Close()
					return
				}
				cancel()
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					return
				}
			case <-done:
				return
			}
		}
	}()

	defer close(done)

	// Keep connection open and read (to detect closure)
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}
}

type BroadcastRequest struct {
	TeacherID string      `json:"teacher_id"`
	Payload   interface{} `json:"payload"`
}

func HandleInternalBroadcast(w http.ResponseWriter, r *http.Request) {
	if !requireInternalAuth(w, r) {
		return
	}
	limitBody(w, r, 16384)

	var req BroadcastRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	payload, err := json.Marshal(req.Payload)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	GlobalHub.Broadcast(req.TeacherID, payload)

	w.WriteHeader(http.StatusOK)
}

func jwtSecret() string {
	return os.Getenv("SECRET_KEY")
}

func validateJWToken(tokenString string) (uuid.UUID, error) {
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(jwtSecret()), nil
	})
	if err != nil || !token.Valid {
		return uuid.Nil, fmt.Errorf("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return uuid.Nil, fmt.Errorf("invalid claims")
	}

	sub, err := claims.GetSubject()
	if err != nil || sub == "" {
		return uuid.Nil, fmt.Errorf("missing sub claim")
	}

	uid, err := uuid.Parse(sub)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid sub uuid: %w", err)
	}

	return uid, nil
}
