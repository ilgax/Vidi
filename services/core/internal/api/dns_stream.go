package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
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
	Retryable bool   `json:"retryable"`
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
	conn.SetReadLimit(4096)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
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
	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Time{})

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
			_ = conn.WriteJSON(dnsStreamAck{OK: false, Retryable: false})
			continue
		}

		if bindingErr := validateBrowsingQuestionBinding(req.Domain, req.Browsing); bindingErr != nil {
			slog.Warn(
				"dns stream: rejecting mismatched browsing metadata",
				"message_id", req.MessageID,
				"domain", req.Domain,
				"err", bindingErr,
			)
			if req.BrowsingOnly {
				if writeErr := conn.WriteJSON(dnsStreamAck{
					MessageID: req.MessageID,
					OK:        false,
					Retryable: false,
				}); writeErr != nil {
					return
				}
				continue
			}
			// Preserve ordinary raw DNS diagnostics while discarding only the
			// untrusted teacher-facing browsing attachment.
			req.Browsing = nil
		}

		if _, err := processDnsLogEntryWithMessageID(
			r.Context(),
			req.DnsLogRequest,
			req.MessageID,
		); err != nil {
			slog.Error("dns stream: processing failed", "service", "core", "event_type", "dns.persistence_failed", "device_id", req.DeviceID, "message_id", req.MessageID, "err", err)
			permanent := errors.Is(err, errPermanentDnsLog)
			if permanent {
				if device, parseErr := uuid.Parse(req.DeviceID); parseErr == nil {
					RecordBlackbox(r.Context(), device, "dns", "dns.permanent_rejection", "error", map[string]any{"message_id": req.MessageID, "error_category": "permanent_rejection"})
				}
			}
			if writeErr := conn.WriteJSON(dnsStreamAck{
				MessageID: req.MessageID,
				OK:        false,
				Retryable: !permanent,
			}); writeErr != nil {
				return
			}
			continue
		}
		if err := conn.WriteJSON(dnsStreamAck{MessageID: req.MessageID, OK: true, Retryable: false}); err != nil {
			slog.Error("dns stream: acknowledgement failed", "service", "core", "event_type", "dns.acknowledgement_failed", "device_id", req.DeviceID, "message_id", req.MessageID, "err", err)
			return
		}
	}
}
