package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"vidi-core/internal/db"
)

type BlockRule struct {
	Domain   string  `json:"domain"`
	DeviceID *string `json:"device_id"`
}

func HandleGetBlocks(w http.ResponseWriter, r *http.Request) {
	if dnsApiKey != "" && r.Header.Get("X-DNS-Key") != dnsApiKey {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	rows, err := db.Pool.Query(r.Context(), "SELECT domain, device_id FROM block_rules")
	if err != nil {
		slog.Error("failed to query block rules", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var rules []BlockRule
	for rows.Next() {
		var r BlockRule
		if err := rows.Scan(&r.Domain, &r.DeviceID); err != nil {
			continue
		}
		rules = append(rules, r)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": rules})
}
