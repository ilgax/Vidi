package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"time"

	"vidi-core/internal/db"

	"github.com/google/uuid"
)

var dnsApiKey = os.Getenv("DNS_API_KEY")

type DnsLogRequest struct {
	DeviceID string `json:"device_id"`
	Domain   string `json:"domain"`
	Blocked  bool   `json:"blocked"`
	IP       string `json:"ip"`
}

func HandleDnsLog(w http.ResponseWriter, r *http.Request) {
	if dnsApiKey != "" && r.Header.Get("X-DNS-Key") != dnsApiKey {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req DnsLogRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	deviceID, err := uuid.Parse(req.DeviceID)
	if err != nil {
		http.Error(w, "invalid device_id", http.StatusBadRequest)
		return
	}

	// 1. Insert into dns_logs hypertable
	_, err = db.Pool.Exec(r.Context(),
		"INSERT INTO dns_logs (device_id, domain, blocked, queried_at) VALUES ($1, $2, $3, $4)",
		deviceID, req.Domain, req.Blocked, time.Now(),
	)
	if err != nil {
		slog.Error("failed to insert dns log", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	// 2. If IP is provided, update device table (IP Intelligence signal)
	if req.IP != "" {
		go func() {
			_, err := db.Pool.Exec(context.Background(),
				"UPDATE devices SET last_ip = $1, last_checkin = $2 WHERE id = $3",
				req.IP, time.Now(), deviceID,
			)
			if err != nil {
				slog.Error("failed to update device ip", "err", err)
			}
		}()
	}

	w.WriteHeader(http.StatusCreated)
}
