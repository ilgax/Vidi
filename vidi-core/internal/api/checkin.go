package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"vidi-core/internal/db"
	"vidi-core/internal/intel"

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
	_ = json.NewDecoder(r.Body).Decode(&req)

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
	_, _ = db.Pool.Exec(r.Context(),
		"UPDATE devices SET last_checkin = $1, last_ip = $2, os_version = COALESCE(NULLIF($3, ''), os_version), model = COALESCE(NULLIF($4, ''), model), name = COALESCE(NULLIF($5, ''), name) WHERE id = $6",
		now, clientIP, req.OsVersion, req.Model, req.Name, deviceID,
	)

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
	_ = db.Pool.QueryRow(r.Context(), "SELECT status FROM devices WHERE id = $1", deviceID).Scan(&status)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data": map[string]string{"status": status},
	})
}
