package api

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/gorilla/websocket"
)

var streamUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow internal origins
	},
}

type dnsStreamMessage struct {
	MessageID string `json:"message_id"`
	DnsLogRequest
}

type dnsStreamAck struct {
	MessageID string `json:"message_id"`
	OK        bool   `json:"ok"`
}

func HandleDnsStream(w http.ResponseWriter, r *http.Request) {
	conn, err := streamUpgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("dns stream: upgrade failed", "err", err)
		return
	}
	defer func() {
		_ = conn.Close()
	}()

	// Authenticate first frame
	_, authMsg, err := conn.ReadMessage()
	if err != nil {
		slog.Error("dns stream: auth read failed", "err", err)
		return
	}

	var authReq struct {
		ApiKey string `json:"api_key"`
	}
	if err := json.Unmarshal(authMsg, &authReq); err != nil || dnsApiKey == "" || subtle.ConstantTimeCompare([]byte(authReq.ApiKey), []byte(dnsApiKey)) != 1 {
		slog.Warn("dns stream: unauthorized")
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "unauthorized"))
		return
	}

	slog.Info("dns stream: connected and authenticated")

	// Ready to receive logs
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				slog.Error("dns stream: read err", "err", err)
			}
			break
		}

		var req dnsStreamMessage
		if err := json.Unmarshal(msg, &req); err != nil {
			slog.Warn("dns stream: invalid message", "err", err)
			continue
		}
		if req.MessageID == "" {
			slog.Warn("dns stream: message missing id")
			_ = conn.WriteJSON(dnsStreamAck{OK: false})
			continue
		}

		if _, err := processDnsLogEntry(r.Context(), req.DnsLogRequest); err != nil {
			slog.Error("dns stream: processing failed", "err", err)
			if writeErr := conn.WriteJSON(dnsStreamAck{MessageID: req.MessageID, OK: false}); writeErr != nil {
				return
			}
			continue
		}
		if err := conn.WriteJSON(dnsStreamAck{MessageID: req.MessageID, OK: true}); err != nil {
			slog.Error("dns stream: acknowledgement failed", "err", err)
			return
		}
	}
}
