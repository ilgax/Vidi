package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
)

type CheckinRequest struct {
	OsVersion string `json:"os_version"`
	Model     string `json:"model"`
	Name      string `json:"name"`
}

func HandleCheckin(w http.ResponseWriter, r *http.Request) {
	deviceIDStr := r.Header.Get("X-Device-ID")
	if deviceIDStr == "" {
		http.Error(w, "missing X-Device-ID", http.StatusBadRequest)
		return
	}

	deviceID, err := uuid.Parse(deviceIDStr)
	if err != nil {
		http.Error(w, "invalid device_id", http.StatusBadRequest)
		return
	}

	var req CheckinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		slog.Warn("checkin: invalid JSON body", "device_id", deviceID, "err", err)
	}

	// 1. Resolve device
	var studentID uuid.UUID
	err = db.Pool.QueryRow(r.Context(), "SELECT student_id FROM devices WHERE id = $1", deviceID).Scan(&studentID)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}

	now := time.Now()
	clientIP := r.Header.Get("X-Forwarded-For")
	if clientIP == "" {
		clientIP = r.RemoteAddr
	}
	if idx := strings.LastIndex(clientIP, ":"); idx != -1 {
		clientIP = clientIP[:idx]
	}

	// 2. Update device metadata
	if _, err := db.Pool.Exec(r.Context(),
		"UPDATE devices SET last_checkin = $1, last_ip = $2, os_version = COALESCE(NULLIF($3, ''), os_version), model = COALESCE(NULLIF($4, ''), model), name = COALESCE(NULLIF($5, ''), name) WHERE id = $6",
		now, clientIP, req.OsVersion, req.Model, req.Name, deviceID,
	); err != nil {
		slog.Error("checkin: device update failed", "device_id", deviceID, "err", err)
	}

	// 3. IP Scoring (Async)
	go func() {
		if clientIP != "" && !intel.IsPrivate(clientIP) {
			info, _ := intel.Lookup(context.Background(), clientIP)
			if info != nil {
				_, _ = db.Pool.Exec(context.Background(),
					"UPDATE devices SET last_asn = $1, last_ip_type = $2 WHERE id = $3",
					info.ASN, info.IPType, deviceID,
				)
				_, _ = ScoreCheckin(context.Background(), deviceID, studentID, info)
			} else {
				_, _ = ScoreCheckin(context.Background(), deviceID, studentID, nil)
			}
		} else {
			_, _ = ScoreCheckin(context.Background(), deviceID, studentID, nil)
		}
	}()

	// 4. Return status
	var status string
	if err := db.Pool.QueryRow(r.Context(), "SELECT status FROM devices WHERE id = $1", deviceID).Scan(&status); err != nil {
		slog.Error("checkin: failed to read status", "device_id", deviceID, "err", err)
		status = "unknown"
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data": map[string]string{"status": status},
	})
}
