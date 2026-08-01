package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"core/internal/db"
)

type BlockRule struct {
	Domain   string  `json:"domain"`
	DeviceID *string `json:"device_id"`
	Action   string  `json:"action"`
}

func HandleGetBlocks(w http.ResponseWriter, r *http.Request) {
	if !requireDnsKeyAuth(w, r) {
		return
	}

	var rules []BlockRule
	ctx := r.Context()

	// Global rules — student_id IS NULL, active=true — expand to ALL devices
	// under the teacher(s) who created the rule
	globalRows, err := db.Pool.Query(ctx,
		`SELECT br.domain, d.id::text AS device_id, br.action
		 FROM block_rules br
		 JOIN users u ON u.created_by = br.created_by AND u.role = 'student'
		 JOIN devices d ON d.student_id = u.id
		 WHERE br.active = true AND br.student_id IS NULL`,
	)
	if err != nil {
		slog.Error("failed to query global block rules", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer globalRows.Close()

	for globalRows.Next() {
		var domain, deviceID, action string
		if err := globalRows.Scan(&domain, &deviceID, &action); err != nil {
			continue
		}
		rules = append(rules, BlockRule{Domain: domain, DeviceID: &deviceID, Action: action})
	}

	// Per-student rules — student_id IS NOT NULL, active=true — join to devices
	perStudentRows, err := db.Pool.Query(ctx,
		`SELECT br.domain, d.id::text AS device_id, br.action
		 FROM block_rules br
		 JOIN devices d ON d.student_id = br.student_id
		 WHERE br.active = true AND br.student_id IS NOT NULL`,
	)
	if err != nil {
		slog.Error("failed to query per-student block rules", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer perStudentRows.Close()

	for perStudentRows.Next() {
		var domain, deviceID, action string
		if err := perStudentRows.Scan(&domain, &deviceID, &action); err != nil {
			continue
		}
		rules = append(rules, BlockRule{Domain: domain, DeviceID: &deviceID, Action: action})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": rules})
}
