package api

import (
	"net/http"
	"strconv"
	"time"
)

// Legacy entries intentionally have no v2 severity, audience, lifecycle or push.
func HandleLegacyIncidentHistory(w http.ResponseWriter, r *http.Request) {
	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if r.URL.Query().Get("offset") == "" {
		offset = 0
		err = nil
	}
	if err != nil || offset < 0 || offset > 100000 {
		http.Error(w, "invalid offset", 400)
		return
	}
	user := teacherFromCtx(r.Context())
	rows, err := dbForContext(r.Context()).Query(r.Context(), `SELECT a.id::text,a.type,a.triggered_at,a.resolved_at,concat_ws(' ',s.name,s.surname),COALESCE(d.name,'') FROM alerts a JOIN devices d ON d.id=a.device_id JOIN users s ON s.id=d.student_id WHERE s.created_by=$1 AND a.triggered_at>=now()-interval '30 days' ORDER BY a.triggered_at DESC,a.id LIMIT 51 OFFSET $2`, user.ID, offset)
	if err != nil {
		http.Error(w, "legacy history unavailable", 500)
		return
	}
	defer rows.Close()
	type legacy struct {
		ID         string     `json:"id"`
		Type       string     `json:"type"`
		At         time.Time  `json:"triggered_at"`
		ResolvedAt *time.Time `json:"resolved_at"`
		Student    string     `json:"student_name"`
		Device     string     `json:"device_name"`
		Legacy     bool       `json:"legacy"`
	}
	items := []legacy{}
	for rows.Next() {
		var item legacy
		item.Legacy = true
		if err = rows.Scan(&item.ID, &item.Type, &item.At, &item.ResolvedAt, &item.Student, &item.Device); err != nil {
			http.Error(w, "legacy history unavailable", 500)
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		http.Error(w, "legacy history unavailable", 500)
		return
	}
	more := len(items) > 50
	if more {
		items = items[:50]
	}
	writeJSON(w, 200, map[string]any{"items": items, "has_more": more})
}
