package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// Scope applies identically to list, detail, acknowledgement and correlation.
// The dev role does not confer global access through teacher endpoints.
const teacherIncidentScope = `i.audience IN ('teacher','both') AND (
 EXISTS(SELECT 1 FROM users s WHERE s.id=i.student_id AND s.created_by=$1) OR
 EXISTS(SELECT 1 FROM incident_affected a JOIN users s ON s.id=a.student_id WHERE a.incident_id=i.id AND s.created_by=$1))`
const teacherAttention = `i.resolved_at IS NULL AND (NOT i.suppressed OR i.suppression_reason='mute') AND i.root_id IS NULL AND
 (i.audience <> 'both' OR EXISTS(SELECT 1 FROM incident_affected a JOIN users s ON s.id=a.student_id WHERE a.incident_id=i.id AND a.recovered_at IS NULL AND a.impacted AND s.created_by=$1 AND NOT EXISTS(SELECT 1 FROM incident_mutes m WHERE m.student_id=a.student_id AND m.user_id=$1 AND m.until_at>now()))) AND
 (i.teacher_severity='critical' OR (i.teacher_severity='warning' AND i.requires_attention)) AND
 (i.confirmed OR NOT EXISTS(SELECT 1 FROM incident_mutes m JOIN users s ON s.id=m.student_id
 WHERE m.student_id=i.student_id AND m.user_id=s.created_by AND m.until_at>now()))`

func incidentAPIMode(w http.ResponseWriter, r *http.Request) (bool, bool) {
	dev := strings.HasPrefix(r.URL.Path, "/api/teacher/system-incidents")
	if dev && teacherFromCtx(r.Context()).Role != "dev" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return dev, false
	}
	return dev, true
}
func incidentScope(dev bool) string {
	if dev {
		return `i.audience IN ('dev','both') AND $1::uuid IS NOT NULL`
	}
	return teacherIncidentScope
}

func incidentProjection(dev bool) string {
	countScope := "s.created_by=$1"
	if dev {
		countScope = "$1::uuid IS NOT NULL"
	}
	columns := incidentColumns
	affectedScope := countScope
	if !dev {
		affectedScope += ` AND a.impacted AND NOT EXISTS(SELECT 1 FROM incident_mutes m WHERE m.student_id=a.student_id AND m.user_id=$1 AND m.until_at>now())`
	}
	if !dev {
		columns = strings.Replace(columns, "i.student_id,i.device_id", `CASE WHEN EXISTS(SELECT 1 FROM users owner WHERE owner.id=i.student_id AND owner.created_by=$1) THEN i.student_id END,CASE WHEN EXISTS(SELECT 1 FROM users owner WHERE owner.id=i.student_id AND owner.created_by=$1) THEN i.device_id END`, 1)
	}
	if !dev {
		columns = strings.Replace(columns, "i.suppressed,i.suppression_reason", `CASE WHEN i.confirmed THEN false WHEN EXISTS(SELECT 1 FROM incident_mutes m WHERE m.student_id=i.student_id AND m.user_id=$1 AND m.until_at>now()) THEN true WHEN i.suppression_reason='mute' THEN false ELSE i.suppressed END,CASE WHEN NOT i.confirmed AND EXISTS(SELECT 1 FROM incident_mutes m WHERE m.student_id=i.student_id AND m.user_id=$1 AND m.until_at>now()) THEN 'mute' WHEN i.suppression_reason='mute' THEN '' ELSE i.suppression_reason END`, 1)
	}
	return columns + `,EXISTS(SELECT 1 FROM incident_acknowledgements k WHERE k.incident_id=i.id AND k.user_id=$1),
 COALESCE((SELECT concat_ws(' ',s.name,s.surname) FROM users s WHERE s.id=i.student_id AND ` + countScope + `),''),
 COALESCE((SELECT d.name FROM devices d JOIN users s ON s.id=d.student_id WHERE d.id=i.device_id AND ` + countScope + `),''),
 (SELECT count(DISTINCT a.student_id) FROM incident_affected a JOIN users s ON s.id=a.student_id WHERE a.incident_id=i.id AND a.recovered_at IS NULL AND ` + affectedScope + `)`
}
func presentIncident(i *Incident, dev bool) {
	if i.Type == "app_access_request" {
		var safe struct {
			ID *uuid.UUID `json:"request_id"`
		}
		if json.Unmarshal(i.Details, &safe) == nil {
			i.AccessRequestID = safe.ID
		}
	}
	if i.Type == iosComplianceIncident {
		var safe struct {
			App *IOSComplianceProjection `json:"app_compliance"`
		}
		if json.Unmarshal(i.Details, &safe) == nil && safe.App != nil {
			if id, err := appBlockIdentifier(appBlockIOS, safe.App.BundleID); err == nil && id == safe.App.BundleID {
				safe.App.DisplayName = appBlockLimitString(safe.App.DisplayName, 128)
				if !oneOf(safe.App.ResolutionReason, "", "app_absent", "restriction_no_longer_applies", "monitoring_ended") {
					safe.App.ResolutionReason = ""
				}
				i.AppCompliance = safe.App
			}
		}
	}
	if i.Type == "android_user_switch" {
		var activity struct {
			Interval *UserSwitchInterval `json:"interval"`
		}
		if json.Unmarshal(i.Details, &activity) == nil {
			i.Interval = activity.Interval
		}
	}
	i.Severity = stringValue(i.TeacherSeverity)
	if dev {
		i.Severity = stringValue(i.DevSeverity)
	} else {
		i.Details = nil
		i.Component = ""
		if i.Audience == "both" {
			i.Impacted = i.AffectedCount > 0
			if !i.Impacted {
				i.Severity = "info"
				i.RequiresAttention = false
			}
		}
	}
}
func getIncident(ctx context.Context, id uuid.UUID, user teacherCtx, dev bool) (Incident, error) {
	var i Incident
	scope := incidentScope(dev)
	if !dev {
		scope += ` AND (i.resolved_at IS NULL OR i.resolved_at>=now()-interval '30 days')`
	}
	err := scanIncident(dbForContext(ctx).QueryRow(ctx, `SELECT `+incidentProjection(dev)+` FROM incidents i WHERE i.id=$2 AND `+scope, user.ID, id), &i, &i.Acknowledged, &i.StudentName, &i.DeviceName, &i.AffectedCount)
	presentIncident(&i, dev)
	return i, err
}

func HandleIncidentList(w http.ResponseWriter, r *http.Request) {
	dev, ok := incidentAPIMode(w, r)
	if !ok {
		return
	}
	user := teacherFromCtx(r.Context())
	q := r.URL.Query()
	limit, offset := 50, 0
	for k, dest := range map[string]*int{"limit": &limit, "offset": &offset} {
		if v := q.Get(k); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || (k == "limit" && (n < 1 || n > 100)) || n > 100000 {
				http.Error(w, "invalid pagination", 400)
				return
			}
			*dest = n
		}
	}
	args := []any{user.ID}
	where := incidentScope(dev) + ` AND ` + notDismissed
	add := func(clause string, value any) {
		args = append(args, value)
		where += " AND " + fmt.Sprintf(clause, len(args))
	}
	if v := q.Get("id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			http.Error(w, "invalid id", 400)
			return
		}
		add("i.id=$%d", id)
	}
	view := q.Get("view")
	if view == "attention" {
		if dev {
			where += ` AND i.resolved_at IS NULL`
		} else {
			where += " AND " + teacherAttention
		}
	}
	if view != "" && view != "attention" && view != "history" {
		http.Error(w, "invalid view", 400)
		return
	}
	if !dev {
		where += ` AND (i.resolved_at IS NULL OR i.resolved_at>=now()-interval '30 days')`
	}
	if v := q.Get("severity"); v != "" {
		if !oneOf(v, "info", "warning", "critical") || (dev && v == "info") {
			http.Error(w, "invalid severity", 400)
			return
		}
		col := "teacher_severity"
		if dev {
			col = "dev_severity"
		}
		add("i."+col+"=$%d", v)
	}
	if v := q.Get("type"); v != "" {
		if _, ok := incidentCatalog[v]; !ok {
			http.Error(w, "invalid type", 400)
			return
		}
		add("i.type=$%d", v)
	}
	if v := q.Get("component"); v != "" {
		add("i.component=$%d", v)
	}
	ownerScope := "true"
	if !dev {
		ownerScope = "s.created_by=$1"
	}
	for _, field := range []string{"student_id", "device_id"} {
		if v := q.Get(field); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				http.Error(w, "invalid id", 400)
				return
			}
			add("((i."+field+"=$%[1]d AND EXISTS(SELECT 1 FROM users s WHERE s.id=i.student_id AND "+ownerScope+")) OR EXISTS(SELECT 1 FROM incident_affected a JOIN users s ON s.id=a.student_id WHERE a.incident_id=i.id AND a."+field+"=$%[1]d AND "+func() string {
				if dev {
					return "true"
				}
				return "s.created_by=$1"
			}()+"))", id)
		}
	}
	if v := q.Get("state"); v != "" {
		switch v {
		case "active":
			where += " AND i.resolved_at IS NULL"
		case "resolved":
			where += " AND i.resolved_at IS NOT NULL"
		default:
			http.Error(w, "invalid state", 400)
			return
		}
	}
	if v := q.Get("acknowledged"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			http.Error(w, "invalid acknowledgement", 400)
			return
		}
		add("EXISTS(SELECT 1 FROM incident_acknowledgements k WHERE k.incident_id=i.id AND k.user_id=$1)=$%d", b)
	}
	for _, field := range []string{"from", "to"} {
		if v := q.Get(field); v != "" {
			at, err := time.Parse(time.RFC3339, v)
			if err != nil {
				http.Error(w, "invalid date", 400)
				return
			}
			op := ">="
			if field == "to" {
				op = "<="
			}
			add("i.last_seen_at"+op+"$%d", at)
		}
	}
	if v := q.Get("search"); v != "" {
		if len(v) > 200 {
			http.Error(w, "search too long", 400)
			return
		}
		add(`(EXISTS(SELECT 1 FROM users s LEFT JOIN devices d ON d.id=i.device_id WHERE s.id=i.student_id AND `+ownerScope+` AND (concat_ws(' ',s.name,s.surname) ILIKE $%[1]d OR d.name ILIKE $%[1]d)) OR EXISTS(SELECT 1 FROM incident_affected a JOIN users s ON s.id=a.student_id JOIN devices d ON d.id=a.device_id WHERE a.incident_id=i.id AND `+ownerScope+` AND (concat_ws(' ',s.name,s.surname) ILIKE $%[1]d OR d.name ILIKE $%[1]d)))`, "%"+v+"%")
	}
	args = append(args, limit+1, offset)
	rows, err := dbForContext(r.Context()).Query(r.Context(), `SELECT `+incidentProjection(dev)+` FROM incidents i WHERE `+where+fmt.Sprintf(` ORDER BY i.last_seen_at DESC,i.id LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		http.Error(w, "incident query failed", 500)
		return
	}
	defer rows.Close()
	items := []Incident{}
	for rows.Next() {
		var i Incident
		if err = scanIncident(rows, &i, &i.Acknowledged, &i.StudentName, &i.DeviceName, &i.AffectedCount); err != nil {
			http.Error(w, "incident read failed", 500)
			return
		}
		presentIncident(&i, dev)
		items = append(items, i)
	}
	if rows.Err() != nil {
		http.Error(w, "incident read failed", 500)
		return
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	writeJSON(w, 200, map[string]any{"items": items, "has_more": more, "offset": offset})
}

func HandleIncidentDetail(w http.ResponseWriter, r *http.Request) {
	dev, ok := incidentAPIMode(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid id", 400)
		return
	}
	user := teacherFromCtx(r.Context())
	i, err := getIncident(r.Context(), id, user, dev)
	if err != nil {
		http.Error(w, "incident not found", 404)
		return
	}
	after := int64(0)
	if v := r.URL.Query().Get("after"); v != "" {
		after, err = strconv.ParseInt(v, 10, 64)
		if err != nil || after < 0 {
			http.Error(w, "invalid cursor", 400)
			return
		}
	}
	rows, err := dbForContext(r.Context()).Query(r.Context(), `SELECT id,kind,occurred_at,CASE WHEN $3 THEN details ELSE jsonb_build_object('state',details->'state','severity',details->'teacher_severity') END FROM incident_events WHERE incident_id=$1 AND id>$2 AND ($3 OR teacher_visible OR (kind IN ('acknowledged','suppression_changed') AND details->>'user_id'=$4)) ORDER BY id LIMIT 101`, id, after, dev, user.ID.String())
	if err != nil {
		http.Error(w, "timeline unavailable", 500)
		return
	}
	type event struct {
		ID      int64           `json:"id"`
		Kind    string          `json:"kind"`
		At      time.Time       `json:"occurred_at"`
		Details json.RawMessage `json:"details"`
	}
	events := []event{}
	for rows.Next() {
		var e event
		if err = rows.Scan(&e.ID, &e.Kind, &e.At, &e.Details); err != nil {
			break
		}
		events = append(events, e)
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil || rowErr != nil {
		http.Error(w, "timeline unavailable", 500)
		return
	}
	more := len(events) > 100
	if more {
		events = events[:100]
	}
	affectedOffset := 0
	if value := r.URL.Query().Get("affected_offset"); value != "" {
		affectedOffset, err = strconv.Atoi(value)
		if err != nil || affectedOffset < 0 || affectedOffset > 100000 {
			http.Error(w, "invalid affected offset", 400)
			return
		}
	}
	affectedRows, err := dbForContext(r.Context()).Query(r.Context(), `SELECT a.student_id,a.device_id,concat_ws(' ',s.name,s.surname),COALESCE(d.name,''),a.recovered_at FROM incident_affected a JOIN users s ON s.id=a.student_id JOIN devices d ON d.id=a.device_id WHERE a.incident_id=$1 AND ($3 OR s.created_by=$2) ORDER BY s.id,d.id LIMIT 101 OFFSET $4`, id, user.ID, dev, affectedOffset)
	if err != nil {
		http.Error(w, "affected students unavailable", 500)
		return
	}
	defer affectedRows.Close()
	affected := []map[string]any{}
	for affectedRows.Next() {
		var student, device uuid.UUID
		var name, deviceName string
		var recovered *time.Time
		if err = affectedRows.Scan(&student, &device, &name, &deviceName, &recovered); err != nil {
			http.Error(w, "affected students unavailable", 500)
			return
		}
		affected = append(affected, map[string]any{"student_id": student, "device_id": device, "student_name": name, "device_name": deviceName, "recovered_at": recovered})
	}
	if affectedRows.Err() != nil {
		http.Error(w, "affected students unavailable", 500)
		return
	}
	affectedMore := len(affected) > 100
	if affectedMore {
		affected = affected[:100]
	}
	writeJSON(w, 200, map[string]any{"incident": i, "events": events, "has_more_events": more, "affected": affected, "has_more_affected": affectedMore})
}

func HandleIncidentAcknowledge(w http.ResponseWriter, r *http.Request) {
	dev, ok := incidentAPIMode(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid id", 400)
		return
	}
	user := teacherFromCtx(r.Context())
	scope := incidentScope(dev)
	if !dev {
		scope += ` AND (i.resolved_at IS NULL OR i.resolved_at>=now()-interval '30 days')`
	}
	err = withDBTransaction(r.Context(), func(tx sqlExecutor) error {
		tag, err := tx.Exec(r.Context(), `INSERT INTO incident_acknowledgements(incident_id,user_id,acknowledged_at) SELECT i.id,$1,now() FROM incidents i WHERE i.id=$2 AND `+scope+` ON CONFLICT DO NOTHING`, user.ID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var exists bool
			err = tx.QueryRow(r.Context(), `SELECT true FROM incidents i WHERE i.id=$2 AND `+scope, user.ID, id).Scan(&exists)
			return err
		}
		return incidentEvent(r.Context(), tx, id, time.Now(), "acknowledged", map[string]any{"user_id": user.ID.String()}, false)
	})
	if err != nil {
		http.Error(w, "incident not found", 404)
		return
	}
	broadcastIncident(r.Context(), id)
	writeJSON(w, 200, map[string]bool{"acknowledged": true})
}

// notDismissed hides incidents the current user deleted from their list until
// the problem happens again.
const notDismissed = `NOT EXISTS(SELECT 1 FROM incident_acknowledgements k WHERE k.incident_id=i.id AND k.user_id=$1 AND k.dismissed_occurrence_count>=i.occurrence_count)`

// HandleIncidentDelete removes an acknowledged incident from the current
// user's list. The incident itself stays, so other teachers still see it, and
// it returns to the list if the problem happens again.
func HandleIncidentDelete(w http.ResponseWriter, r *http.Request) {
	dev, ok := incidentAPIMode(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid id", 400)
		return
	}
	user := teacherFromCtx(r.Context())
	scope := incidentScope(dev)
	db := dbForContext(r.Context())
	tag, err := db.Exec(r.Context(), `UPDATE incident_acknowledgements k SET dismissed_occurrence_count=i.occurrence_count FROM incidents i WHERE k.incident_id=i.id AND k.user_id=$1 AND i.id=$2 AND `+scope, user.ID, id)
	if err != nil {
		http.Error(w, "incident unavailable", 500)
		return
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if db.QueryRow(r.Context(), `SELECT true FROM incidents i WHERE i.id=$2 AND `+scope, user.ID, id).Scan(&exists) != nil {
			http.Error(w, "incident not found", 404)
			return
		}
		http.Error(w, "acknowledge the incident first", http.StatusConflict)
		return
	}
	broadcastIncident(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
}

func HandleIncidentCounts(w http.ResponseWriter, r *http.Request) {
	user := teacherFromCtx(r.Context())
	var teacher, dev int
	err := dbForContext(r.Context()).QueryRow(r.Context(), `SELECT count(*) FILTER(WHERE `+teacherIncidentScope+` AND `+teacherAttention+` AND NOT EXISTS(SELECT 1 FROM incident_acknowledgements k WHERE k.incident_id=i.id AND k.user_id=$1)),count(*) FILTER(WHERE $2='dev' AND i.audience IN ('dev','both') AND i.resolved_at IS NULL AND NOT EXISTS(SELECT 1 FROM incident_acknowledgements k WHERE k.incident_id=i.id AND k.user_id=$1)) FROM incidents i`, user.ID, user.Role).Scan(&teacher, &dev)
	if err != nil {
		http.Error(w, "counts unavailable", 500)
		return
	}
	writeJSON(w, 200, map[string]int{"teacher": teacher, "dev": dev})
}

func HandleIncidentCatalog(w http.ResponseWriter, r *http.Request) {
	result := []IncidentType{}
	for _, c := range incidentCatalog {
		if c.Audience != "dev" || teacherFromCtx(r.Context()).Role == "dev" {
			result = append(result, c)
		}
	}
	writeJSON(w, 200, result)
}

func HandleIncidentPreference(w http.ResponseWriter, r *http.Request) {
	user := teacherFromCtx(r.Context())
	kind := chi.URLParam(r, "type")
	c, ok := incidentCatalog[kind]
	if !ok {
		http.Error(w, "unknown type", 400)
		return
	}
	if r.Method == "GET" {
		var raw json.RawMessage
		err := dbForContext(r.Context()).QueryRow(r.Context(), `SELECT settings FROM incident_preferences WHERE user_id=$1 AND type=$2`, user.ID, kind).Scan(&raw)
		if err != nil {
			writeJSON(w, 200, IncidentPreference{Visible: true})
			return
		}
		writeJSON(w, 200, raw)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	p := IncidentPreference{Visible: true}
	if err := decodeSingleJSON(r, &p); err != nil {
		http.Error(w, "invalid settings", 400)
		return
	}
	if err := validateIncidentPreference(c, p); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	raw, _ := json.Marshal(p)
	_, err := dbForContext(r.Context()).Exec(r.Context(), `INSERT INTO incident_preferences(user_id,type,settings) VALUES($1,$2,$3) ON CONFLICT(user_id,type) DO UPDATE SET settings=excluded.settings`, user.ID, kind, raw)
	if err != nil {
		http.Error(w, "settings unavailable", 500)
		return
	}
	writeJSON(w, 200, p)
}

func HandleIncidentMute(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid student id", 400)
		return
	}
	user := teacherFromCtx(r.Context())
	var owned bool
	if err = dbForContext(r.Context()).QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND created_by=$2 AND role='student')`, id, user.ID).Scan(&owned); err != nil || !owned {
		http.Error(w, "student not found", 404)
		return
	}
	if r.Method == "DELETE" {
		_, err = dbForContext(r.Context()).Exec(r.Context(), `DELETE FROM incident_mutes WHERE student_id=$1 AND user_id=$2`, id, user.ID)
	} else {
		var body struct {
			Until           time.Time `json:"until"`
			UntilMonitoring bool      `json:"until_monitoring"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if decodeSingleJSON(r, &body) != nil {
			http.Error(w, "invalid mute", 400)
			return
		}
		now := time.Now()
		if body.UntilMonitoring {
			body.Until = now.Add(7 * 24 * time.Hour)
			active, e := isStudentInActiveHours(r.Context(), id)
			if e != nil || active {
				http.Error(w, "monitoring is already active", 400)
				return
			}
		}
		if !body.Until.After(now) || body.Until.After(now.Add(7*24*time.Hour)) {
			http.Error(w, "mute must expire within seven days", 400)
			return
		}
		_, err = dbForContext(r.Context()).Exec(r.Context(), `INSERT INTO incident_mutes(student_id,user_id,until_at,until_monitoring) VALUES($1,$2,$3,$4) ON CONFLICT(student_id) DO UPDATE SET user_id=excluded.user_id,until_at=excluded.until_at,until_monitoring=excluded.until_monitoring,created_at=now()`, id, user.ID, body.Until, body.UntilMonitoring)
	}
	if err != nil {
		http.Error(w, "mute unavailable", 500)
		return
	}
	rows, e := dbForContext(r.Context()).Query(r.Context(), `SELECT i.id FROM incidents i WHERE i.resolved_at IS NULL AND (i.student_id=$1 OR EXISTS(SELECT 1 FROM incident_affected a WHERE a.incident_id=i.id AND a.student_id=$1))`, id)
	if e == nil {
		var ids []uuid.UUID
		for rows.Next() {
			var incidentID uuid.UUID
			if rows.Scan(&incidentID) == nil {
				ids = append(ids, incidentID)
			}
		}
		rows.Close()
		for _, incidentID := range ids {
			if e = incidentEvent(r.Context(), dbForContext(r.Context()), incidentID, time.Now(), "suppression_changed", map[string]any{"user_id": user.ID.String(), "muted": r.Method != "DELETE"}, false); e == nil {
				broadcastIncident(r.Context(), incidentID)
			}
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
