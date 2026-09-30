package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"core/internal/db"
)

// ── GET /api/teacher/maintenance ─────────────────────────────────────────────

type maintenanceResponse struct {
	Enabled bool `json:"enabled"`
}

func HandleTeacherGetMaintenance(w http.ResponseWriter, r *http.Request) {
	if teacherFromCtx(r.Context()).Role != "dev" {
		http.Error(w, "dev role required", http.StatusForbidden)
		return
	}
	var raw json.RawMessage
	err := db.Pool.QueryRow(r.Context(),
		`SELECT value FROM system_settings WHERE key = 'maintenance_mode'`,
	).Scan(&raw)

	enabled := false
	if err == nil {
		_ = json.Unmarshal(raw, &enabled)
	}
	writeJSON(w, http.StatusOK, maintenanceResponse{Enabled: enabled})
}

// ── POST /api/teacher/maintenance ────────────────────────────────────────────

type maintenanceSetRequest struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Action  string `json:"action,omitempty"`
	Token   string `json:"token,omitempty"`
}

func HandleTeacherSetMaintenance(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	if t.Role != "dev" {
		http.Error(w, "dev role required", http.StatusForbidden)
		return
	}

	limitBody(w, r, 4096)
	var body maintenanceSetRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	switch strings.TrimSpace(body.Action) {
	case "ios_dns_status":
		HandleTeacherIOSDNSDiagnosticStatus(w, r)
		return
	case "ios_dns_start":
		HandleTeacherIOSDNSDiagnosticStart(w, r)
		return
	case "ios_dns_stop":
		HandleTeacherIOSDNSDiagnosticStop(w, r)
		return
	case "ios_dns_profile_a":
		HandleTeacherIOSDNSDiagnosticProfileA(w, r, body.Token)
		return
	case "ios_dns_profile_b":
		HandleTeacherIOSDNSDiagnosticProfileB(w, r, body.Token)
		return
	case "ios_dns_profile_c":
		HandleTeacherIOSDNSDiagnosticProfileC(w, r, body.Token)
		return
	case "ios_dns_profile_d":
		HandleTeacherIOSDNSDiagnosticProfileD(w, r, body.Token)
		return
	case "":
		// Normal maintenance toggle below.
	default:
		http.Error(w, "unknown maintenance action", http.StatusBadRequest)
		return
	}

	if body.Enabled == nil {
		http.Error(w, "enabled is required", http.StatusBadRequest)
		return
	}

	value, _ := json.Marshal(*body.Enabled)
	if _, err := db.Pool.Exec(r.Context(),
		`INSERT INTO system_settings (key, value)
		 VALUES ('maintenance_mode', $1)
		 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		string(value),
	); err != nil {
		slog.Error("set maintenance: exec failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	if !*body.Enabled {
		if _, err := db.Pool.Exec(r.Context(),
			`DELETE FROM system_settings WHERE key = $1`,
			iosDNSDiagnosticSettingKey,
		); err != nil {
			slog.Error("set maintenance: failed to clear DNS diagnostic session", "err", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
	}

	actorID, actorRole := auditActor(t)
	pool := dbForContext(r.Context())
	go auditEventWithDB(context.Background(), pool, actorID.String(), actorRole,
		"maintenance_set", "system", "maintenance_mode")

	writeJSON(w, http.StatusOK, maintenanceResponse{Enabled: *body.Enabled})
}
