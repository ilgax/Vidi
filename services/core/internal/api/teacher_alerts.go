package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type alertResponse struct {
	ID           string     `json:"id"`
	DeviceID     string     `json:"device_id"`
	StudentID    *string    `json:"student_id,omitempty"`
	StudentName  *string    `json:"student_name,omitempty"`
	DeviceName   *string    `json:"device_name,omitempty"`
	Type         string     `json:"type"`
	Score        int        `json:"score"`
	TriggeredAt  time.Time  `json:"triggered_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
	Acknowledged bool       `json:"acknowledged"`
}

// ── GET /api/teacher/alerts ───────────────────────────────────────────────────

func HandleTeacherListAlerts(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())

	var rows pgxRows
	var err error
	if t.Role == "dev" {
		rows, err = db.Pool.Query(r.Context(),
			`SELECT a.id, a.device_id, a.type, a.score, a.triggered_at, a.resolved_at, a.acknowledged,
			        d.student_id, NULLIF(CONCAT_WS(' ', u.name, u.surname), ''), d.name
			 FROM   alerts a
			 LEFT JOIN devices d ON d.id = a.device_id
			 LEFT JOIN users u ON u.id = d.student_id
			 WHERE  a.resolved_at IS NULL
			 ORDER  BY a.triggered_at DESC`)
	} else {
		rows, err = db.Pool.Query(r.Context(),
			`SELECT a.id, a.device_id, a.type, a.score, a.triggered_at, a.resolved_at, a.acknowledged,
			        d.student_id, NULLIF(CONCAT_WS(' ', u.name, u.surname), ''), d.name
			 FROM   alerts a
			 JOIN   devices d ON d.id = a.device_id
			 JOIN   users   u ON u.id = d.student_id
			 WHERE  a.resolved_at IS NULL
			 AND    u.created_by = $1
			 ORDER  BY a.triggered_at DESC`,
			t.ID)
	}
	if err != nil {
		slog.Error("list alerts: query failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	alerts := make([]alertResponse, 0)
	for rows.Next() {
		var a alertResponse
		var id, deviceID uuid.UUID
		var studentID *uuid.UUID
		if err := rows.Scan(
			&id, &deviceID, &a.Type, &a.Score, &a.TriggeredAt, &a.ResolvedAt, &a.Acknowledged,
			&studentID, &a.StudentName, &a.DeviceName,
		); err != nil {
			slog.Error("list alerts: scan failed", "err", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		a.ID = id.String()
		a.DeviceID = deviceID.String()
		if studentID != nil {
			studentIDString := studentID.String()
			a.StudentID = &studentIDString
		}
		alerts = append(alerts, a)
	}
	writeJSON(w, http.StatusOK, alerts)
}

// ── PUT /api/teacher/alerts/{id} ─────────────────────────────────────────────

type alertUpdateRequest struct {
	Acknowledged *bool      `json:"acknowledged"`
	ResolvedAt   *time.Time `json:"resolved_at"`
}

func HandleTeacherUpdateAlert(w http.ResponseWriter, r *http.Request) {
	if incidentsActive.Load() {
		http.Error(w, "legacy alerts are read-only", http.StatusGone)
		return
	}
	t := teacherFromCtx(r.Context())
	alertID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid alert id", http.StatusBadRequest)
		return
	}

	var body alertUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// 1. Fetch device_id from alert for ownership check.
	var deviceID uuid.UUID
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT device_id FROM alerts WHERE id = $1`, alertID,
	).Scan(&deviceID); err != nil {
		http.Error(w, "alert not found", http.StatusNotFound)
		return
	}

	// 2. Verify ownership.
	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil || !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// 3. Apply updates via RETURNING for a single round-trip.
	var a alertResponse
	var id, devID uuid.UUID
	if err := db.Pool.QueryRow(r.Context(),
		`UPDATE alerts
		 SET    acknowledged = COALESCE($1, acknowledged),
		        resolved_at  = COALESCE($2, resolved_at)
		 WHERE  id = $3
		 RETURNING id, device_id, type, score, triggered_at, resolved_at, acknowledged`,
		body.Acknowledged, body.ResolvedAt, alertID,
	).Scan(&id, &devID, &a.Type, &a.Score, &a.TriggeredAt, &a.ResolvedAt, &a.Acknowledged); err != nil {
		slog.Error("update alert: exec failed", "alert_id", alertID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	a.ID = id.String()
	a.DeviceID = devID.String()
	writeJSON(w, http.StatusOK, a)
}
