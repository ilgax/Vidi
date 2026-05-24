package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"

	"core/internal/db"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Nginx handles CORS
	},
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

type Client struct {
	Hub       *Hub
	Conn      *websocket.Conn
	TeacherID string
}

type Hub struct {
	clients map[string][]*Client // teacher_id -> clients
	mu      sync.Mutex
}

func NewHub() *Hub {
	return &Hub{
		clients: make(map[string][]*Client),
	}
}

var GlobalHub = NewHub()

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
			break
		}
	}
	if len(h.clients[c.TeacherID]) == 0 {
		delete(h.clients, c.TeacherID)
	}
	slog.Info("ws client unregistered", "teacher_id", c.TeacherID)
}

func (h *Hub) Broadcast(teacherID string, message []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if clients, ok := h.clients[teacherID]; ok {
		for _, c := range clients {
			err := c.Conn.WriteMessage(websocket.TextMessage, message)
			if err != nil {
				slog.Error("ws broadcast failed", "err", err)
			}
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
	if err := db.Pool.QueryRow(r.Context(),
		"SELECT is_active FROM users WHERE id = $1", teacherID,
	).Scan(&isActive); err != nil || !isActive {
		http.Error(w, "account inactive or not found", http.StatusUnauthorized)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("ws upgrade failed", "err", err)
		return
	}

	client := &Client{Hub: GlobalHub, Conn: conn, TeacherID: teacherID.String()}
	GlobalHub.Register(client)

	defer func() {
		GlobalHub.Unregister(client)
		_ = conn.Close()
	}()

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
