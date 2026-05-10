package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Nginx handles CORS
	},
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
	teacherID := r.URL.Query().Get("teacher_id") // Nginx will pass this after auth
	if teacherID == "" {
		http.Error(w, "missing teacher_id", http.StatusBadRequest)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("ws upgrade failed", "err", err)
		return
	}

	client := &Client{Hub: GlobalHub, Conn: conn, TeacherID: teacherID}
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
