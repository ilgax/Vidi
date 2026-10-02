package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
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

// checkWSOrigin validates the WebSocket Origin header against explicitly
// configured allowed origins. Development scripts must provide their own
// localhost override; an unset allow-list rejects browser origins.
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

	slog.Warn("ws: origin rejected", "origin", origin)
	return false
}

type Client struct {
	Hub                 *Hub
	Conn                *websocket.Conn
	TeacherID           string
	ownershipProtection bool
	realDev             bool
	send                chan []byte
	v2                  *wsV2
	done                chan struct{}
}

type wsAuthFrame struct {
	Type            string          `json:"type"`
	ProtocolVersion json.RawMessage `json:"protocol_version,omitempty"`
	Token           string          `json:"token"`
	ImpersonateID   string          `json:"impersonate_id,omitempty"`
}

type validatedJWT struct {
	UserID      uuid.UUID
	AuthVersion int
	ExpiresAt   time.Time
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
			if c.done != nil {
				close(c.done)
			}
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
	clients := append([]*Client(nil), h.clients[teacherID]...)
	h.mu.RUnlock()
	for _, c := range clients {
		if c.v2 != nil {
			c.enqueueV2(message)
			continue
		}
		// Legacy queue close and send remain serialized by the Hub mutex. No DB
		// or network work occurs while that mutex is held.
		dropped := false
		h.mu.RLock()
		for _, live := range h.clients[teacherID] {
			if live == c {
				select {
				case c.send <- message:
				default:
					dropped = true
				}
				break
			}
		}
		h.mu.RUnlock()
		if dropped {
			slog.Warn("ws broadcast dropped (slow legacy client)", "teacher_id", teacherID)
		}
	}
}

func (c *Client) writePump() {
	defer func() {
		_ = c.Conn.Close()
	}()
	for message := range c.send {
		if c.ownershipProtection {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			teacherID, parseErr := uuid.Parse(c.TeacherID)
			if parseErr != nil {
				cancel()
				return
			}
			lockedCtx, release, lockErr := acquireTeacherOwnership(ctx, teacherID)
			if lockErr != nil {
				cancel()
				return
			}
			allowed := websocketMessageOwned(lockedCtx, teacherID, message)
			var writeErr error
			if allowed && !c.realDev {
				message, writeErr = panelDeviceResponse(lockedCtx, message)
				allowed = writeErr == nil
			}
			if allowed {
				_ = c.Conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				writeErr = c.Conn.WriteMessage(websocket.TextMessage, message)
			}
			release()
			cancel()
			if writeErr != nil {
				return
			}
			continue
		}
		err := c.Conn.WriteMessage(websocket.TextMessage, message)
		if err != nil {
			slog.Error("ws write failed", "err", err, "teacher_id", c.TeacherID)
			return
		}
	}
}

func HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("token") {
		http.Error(w, "URL credentials are not accepted", http.StatusBadRequest)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("ws upgrade failed", "err", err)
		return
	}
	conn.SetReadLimit(wsSubscriptionBytes)
	defer func() { _ = conn.Close() }()

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var auth wsAuthFrame
	if err := conn.ReadJSON(&auth); err != nil || auth.Type != "auth" || auth.Token == "" {
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "authentication required"),
			time.Now().Add(time.Second),
		)
		return
	}

	if len(auth.ProtocolVersion) > 0 && string(auth.ProtocolVersion) != "2" {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "unsupported protocol version"), time.Now().Add(time.Second))
		return
	}
	identity, err := validateJWToken(auth.Token)
	if err != nil {
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "invalid token"),
			time.Now().Add(time.Second),
		)
		return
	}

	// Verify the account and token version before registering the socket.
	var isActive bool
	var role string
	var authVersion int
	if err := db.Pool.QueryRow(r.Context(),
		"SELECT is_active, role, auth_version FROM users WHERE id = $1", identity.UserID,
	).Scan(&isActive, &role, &authVersion); err != nil || !isActive || authVersion != identity.AuthVersion {
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "account inactive or token stale"),
			time.Now().Add(time.Second),
		)
		return
	}
	if role != "teacher" && role != "dev" {
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "forbidden"),
			time.Now().Add(time.Second),
		)
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	actorID := identity.UserID
	teacherID := actorID
	if auth.ImpersonateID != "" {
		if role != "dev" {
			_ = conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "only dev accounts can impersonate"),
				time.Now().Add(time.Second),
			)
			return
		}
		targetID, parseErr := uuid.Parse(auth.ImpersonateID)
		if parseErr != nil {
			_ = conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "invalid impersonation target"),
				time.Now().Add(time.Second),
			)
			return
		}

		var targetActive bool
		var targetRole string
		if queryErr := db.Pool.QueryRow(r.Context(),
			"SELECT is_active, role FROM users WHERE id = $1", targetID,
		).Scan(&targetActive, &targetRole); queryErr != nil ||
			!targetActive ||
			(targetRole != "teacher") {
			_ = conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "impersonation target unavailable"),
				time.Now().Add(time.Second),
			)
			return
		}
		teacherID = targetID
	}

	client := &Client{Hub: GlobalHub, Conn: conn, TeacherID: teacherID.String(), ownershipProtection: true, realDev: role == "dev" && auth.ImpersonateID == "", send: make(chan []byte, 64), done: make(chan struct{})}
	if len(auth.ProtocolVersion) > 0 {
		client.v2 = newWSV2()
	}
	if !client.Hub.TryRegister(client) {
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "too many connections"),
			time.Now().Add(time.Second),
		)
		return
	}
	ack := map[string]any{"type": "auth_ok"}
	if client.v2 != nil {
		ack["protocol_version"] = 2
	}
	if err := conn.WriteJSON(ack); err != nil {
		client.Hub.Unregister(client)
		return
	}

	if client.v2 != nil {
		go client.writePumpV2()
	} else {
		go client.writePump()
	}

	defer func() {
		client.Hub.Unregister(client)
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
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				reason := wsSessionInvalidReason(ctx, identity, role, teacherID, time.Now())
				cancel()
				if reason != "" {
					slog.Info("ws closing: "+reason, "actor_id", actorID, "teacher_id", teacherID)
					_ = conn.Close()
					return
				}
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
		kind, body, err := conn.ReadMessage()
		if err != nil {
			break
		}
		if client.v2 != nil {
			if kind != websocket.TextMessage {
				break
			}
			client.replaceSubscriptions(body)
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

func validateJWToken(tokenString string) (validatedJWT, error) {
	secret := jwtSecret()
	if secret == "" {
		return validatedJWT{}, fmt.Errorf("signing secret not configured")
	}
	// Admin issues HS256 sessions that always carry exp; anything else is not
	// one of ours.
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		return validatedJWT{}, fmt.Errorf("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return validatedJWT{}, fmt.Errorf("invalid claims")
	}

	sub, err := claims.GetSubject()
	if err != nil || sub == "" {
		return validatedJWT{}, fmt.Errorf("missing sub claim")
	}

	uid, err := uuid.Parse(sub)
	if err != nil {
		return validatedJWT{}, fmt.Errorf("invalid sub uuid: %w", err)
	}

	version, ok := claims["ver"].(float64)
	if !ok || version < 0 || version != math.Trunc(version) || version > math.MaxInt {
		return validatedJWT{}, fmt.Errorf("invalid auth version")
	}

	expiresAt, err := claims.GetExpirationTime()
	if err != nil || expiresAt == nil {
		return validatedJWT{}, fmt.Errorf("missing exp claim")
	}

	return validatedJWT{UserID: uid, AuthVersion: int(version), ExpiresAt: expiresAt.Time}, nil
}

// wsSessionInvalidReason re-applies the connect-time checks to a long-lived
// socket: the session token must not have expired, and the actor must still be
// active with the same role and auth version. An impersonated teacher must
// still be an active teacher. An empty result means the socket may stay open.
func wsSessionInvalidReason(ctx context.Context, identity validatedJWT, role string, teacherID uuid.UUID, now time.Time) string {
	if !now.Before(identity.ExpiresAt) {
		return "session token expired"
	}
	var isActive bool
	var currentRole string
	var currentAuthVersion int
	if err := db.Pool.QueryRow(ctx,
		"SELECT is_active, role, auth_version FROM users WHERE id = $1", identity.UserID,
	).Scan(&isActive, &currentRole, &currentAuthVersion); err != nil ||
		!isActive || currentRole != role || currentAuthVersion != identity.AuthVersion {
		return "actor account inactive, role changed or token stale"
	}
	if teacherID != identity.UserID {
		var targetActive bool
		var targetRole string
		if err := db.Pool.QueryRow(ctx,
			"SELECT is_active, role FROM users WHERE id = $1", teacherID,
		).Scan(&targetActive, &targetRole); err != nil || !targetActive || targetRole != "teacher" {
			return "impersonation target unavailable"
		}
	}
	return ""
}
