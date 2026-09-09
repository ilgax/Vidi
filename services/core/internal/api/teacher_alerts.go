package api

import (
	"log/slog"
	"net/http"
	"time"

	"core/internal/db"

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

// Historical alert records are read-only after the incident cutover.
func HandleTeacherUpdateAlert(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "legacy alerts are read-only", http.StatusGone)
}
