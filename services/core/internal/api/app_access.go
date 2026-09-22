package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"core/internal/fcm"
	"core/internal/security"
)

const accessRequestTTL = 30 * time.Minute
const accessDenialCooldown = 5 * time.Minute

type appAccessInput struct {
	PackageName string    `json:"package_name"`
	Reason      string    `json:"reason"`
	Message     string    `json:"student_message"`
	Duration    string    `json:"requested_duration"`
	Action      string    `json:"action"`
	RequestID   uuid.UUID `json:"request_id"`
}

func accessExpiry(duration string, now time.Time) (time.Time, error) {
	switch duration {
	case "10m":
		return now.Add(10 * time.Minute), nil
	case "30m":
		return now.Add(30 * time.Minute), nil
	case "1h":
		return now.Add(time.Hour), nil
	case "day":
		loc, err := time.LoadLocation(appBlockPolicyLocation())
		if err != nil {
			return time.Time{}, err
		}
		local := now.In(loc)
		return time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc).UTC(), nil
	}
	return time.Time{}, errors.New("invalid duration")
}

func validateAccessInput(b appAccessInput) error {
	if p, err := appBlockPackageName(b.PackageName); err != nil || p != b.PackageName {
		return errors.New("invalid package")
	}
	if !oneOf(b.Reason, "schoolwork", "teacher", "break", "other") || len([]rune(b.Message)) > 280 {
		return errors.New("invalid reason or message")
	}
	_, err := accessExpiry(b.Duration, time.Now())
	return err
}

// Every mutation locks the device first, including creation where no request row
// exists. Policy updates use the same device lock. No request can resolve twice.
func accessDevice(ctx context.Context, tx sqlExecutor, device uuid.UUID, teacher *teacherCtx) (uuid.UUID, error) {
	var student, owner uuid.UUID
	err := tx.QueryRow(ctx, `SELECT d.student_id,s.created_by FROM devices d JOIN users s ON s.id=d.student_id
 JOIN users owner ON owner.id=s.created_by WHERE d.id=$1 AND d.platform='android' AND d.removed_at IS NULL
 AND s.is_active AND owner.is_active FOR UPDATE OF d`, device).Scan(&student, &owner)
	if err != nil {
		return uuid.Nil, err
	}
	// Responsibility, including dev accounts, is the student's current owner.
	if teacher != nil && owner != teacher.ID {
		return uuid.Nil, errAccessForbidden
	}
	return student, nil
}

var errAccessForbidden = errors.New("access request unavailable")

func accessPolicy(ctx context.Context, device uuid.UUID, pkg string) (*AppBlockAppPolicy, error) {
	p, err := appBlockPolicyForDevice(ctx, device)
	if err != nil {
		return nil, err
	}
	for _, app := range p.Apps {
		if app.PackageName == pkg && app.AllowAccessRequests {
			return &app, nil
		}
	}
	return nil, errAccessForbidden
}

func accessAudit(ctx context.Context, tx sqlExecutor, id uuid.UUID, actor uuid.UUID, role, event string, at time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_id,actor_role,action,target_type,target_id,created_at)
 VALUES($1,$2,$3,'app_access_request',$4,$5)`, actor.String(), role, "app_access."+event, id.String(), at)
	return err
}

func finishAccessRequest(ctx context.Context, tx sqlExecutor, id, student, device, actor uuid.UUID, status, role string, now time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE app_access_requests SET status=$2,resolved_at=$3,resolved_by=$4 WHERE id=$1 AND status='pending'`, id, status, now, nullableUUID(actor))
	if err != nil {
		return err
	}
	if err = accessAudit(ctx, tx, id, actor, role, status, now); err != nil {
		return err
	}
	_, err = ObserveIncident(ctx, IncidentObservation{Type: "app_access_request", Key: id.String(), StudentID: &student, DeviceID: &device, At: now, Healthy: true, Details: map[string]any{"request_id": id.String()}})
	return err
}
func nullableUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

// Lifecycle expiry is also run by the incident worker. Authorization checks use
// expires_at directly, so worker scheduling never extends an authorization.
func expireDeviceAccess(ctx context.Context, tx sqlExecutor, device uuid.UUID, now time.Time) error {
	rows, err := tx.Query(ctx, `SELECT id,student_id FROM app_access_requests WHERE device_id=$1 AND status='pending' AND expires_at<=$2`, device, now)
	if err != nil {
		return err
	}
	type pending struct{ id, student uuid.UUID }
	var expired []pending
	for rows.Next() {
		var p pending
		if err = rows.Scan(&p.id, &p.student); err != nil {
			rows.Close()
			return err
		}
		expired = append(expired, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, p := range expired {
		if err = finishAccessRequest(ctx, tx, p.id, p.student, device, uuid.Nil, "expired", "system", now); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `WITH expired AS (UPDATE app_access_grants SET expired_at=$2 WHERE device_id=$1 AND revoked_at IS NULL AND expired_at IS NULL AND expires_at<=$2 RETURNING request_id)
 INSERT INTO audit_events(actor_id,actor_role,action,target_type,target_id,created_at)
 SELECT '', 'system','app_access.grant_expired','app_access_request',request_id::text,$2 FROM expired`, device, now)
	return err
}

func ExpireAppAccess(ctx context.Context) error {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT DISTINCT device_id FROM app_access_requests WHERE status='pending' AND expires_at<=now()
 UNION SELECT device_id FROM app_access_grants WHERE revoked_at IS NULL AND expired_at IS NULL AND expires_at<=now()`)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
			if _, err := tx.Exec(ctx, `SELECT id FROM devices WHERE id=$1 FOR UPDATE`, id); err != nil {
				return err
			}
			return expireDeviceAccess(ctx, tx, id, time.Now().UTC())
		}); err != nil {
			return err
		}
	}
	return nil
}

const accessProjection = `SELECT to_jsonb(r) || jsonb_build_object(
 'student_name',concat_ws(' ',s.name,s.surname),'device_name',d.name,
 'grant',(SELECT to_jsonb(g)||jsonb_build_object('status',CASE WHEN revoked_at IS NOT NULL THEN 'revoked' WHEN expires_at<=now() THEN 'expired' ELSE 'active' END,
 'granted_by', (SELECT concat_ws(' ',name,surname) FROM users WHERE id=g.approved_by)) FROM app_access_grants g WHERE g.request_id=r.id))
 FROM app_access_requests r JOIN users s ON s.id=r.student_id JOIN devices d ON d.id=r.device_id `

func accessJSON(ctx context.Context, id uuid.UUID) (json.RawMessage, error) {
	var raw json.RawMessage
	err := dbForContext(ctx).QueryRow(ctx, accessProjection+`WHERE r.id=$1`, id).Scan(&raw)
	return raw, err
}

func createAccess(ctx context.Context, device uuid.UUID, b appAccessInput) (uuid.UUID, bool, error) {
	var id uuid.UUID
	created := false
	err := incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		student, err := accessDevice(ctx, tx, device, nil)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if err = expireDeviceAccess(ctx, tx, device, now); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT id FROM app_access_requests WHERE student_id=$1 AND device_id=$2 AND package_name=$3 AND status='pending'`, student, device, b.PackageName).Scan(&id)
		if err == nil {
			return nil
		}
		if !isNoRows(err) {
			return err
		}
		// An active grant is returned instead of creating overlapping grants.
		err = tx.QueryRow(ctx, `SELECT r.id FROM app_access_requests r JOIN app_access_grants g ON g.request_id=r.id
          JOIN users s ON s.id=r.student_id WHERE r.student_id=$1 AND r.device_id=$2 AND r.package_name=$3
          AND g.revoked_at IS NULL AND g.expires_at>$4 AND s.created_by=r.responsible_teacher_id ORDER BY g.expires_at DESC LIMIT 1`, student, device, b.PackageName, now).Scan(&id)
		if err == nil {
			return nil
		}
		if !isNoRows(err) {
			return err
		}
		app, err := accessPolicy(ctx, device, b.PackageName)
		if err != nil {
			return err
		}
		var cooldown bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM app_access_requests WHERE device_id=$1 AND student_id=$2 AND
   ((package_name=$3 AND status='denied' AND resolved_at>$4) OR created_at>$5))`, device, student, b.PackageName, now.Add(-accessDenialCooldown), now.Add(-10*time.Second)).Scan(&cooldown); err != nil {
			return err
		}
		if cooldown {
			return errAccessCooldown
		}
		// A quota is device-local; a configured allowance is eligible, but grants are
		// still checked against the current policy each time they are consumed.
		if app.DailyAllowanceMS == nil && app.WeeklyAllowanceMS == nil && !incidentBlockingRequired(&AppBlockPolicy{SchoolTimezone: appBlockPolicyLocation(), Apps: []AppBlockAppPolicy{*app}}, now) {
			return errAccessForbidden
		}
		id = uuid.New()
		label := b.PackageName
		if app.AppLabel != nil {
			label = *app.AppLabel
		}
		_, err = tx.Exec(ctx, `INSERT INTO app_access_requests(id,student_id,device_id,responsible_teacher_id,package_name,app_label,reason,student_message,requested_duration,created_at,expires_at,status)
   VALUES($1,$2,$3,(SELECT created_by FROM users WHERE id=$2),$4,$5,$6,$7,$8,$9,$10,'pending')`, id, student, device, b.PackageName, label, b.Reason, b.Message, b.Duration, now, now.Add(accessRequestTTL))
		if err != nil {
			return err
		}
		incident, err := ObserveIncident(ctx, IncidentObservation{Type: "app_access_request", Key: id.String(), StudentID: &student, DeviceID: &device, At: now, Confirmed: true, Impacted: true, Details: map[string]any{"request_id": id.String(), "package_name": b.PackageName}})
		if err != nil {
			return err
		}
		if incident == uuid.Nil {
			return errors.New("request attention unavailable")
		}
		if _, err = tx.Exec(ctx, `UPDATE app_access_requests SET incident_id=$2 WHERE id=$1`, id, incident); err != nil {
			return err
		}
		created = true
		return accessAudit(ctx, tx, id, student, "student", "requested", now)
	})
	return id, created, err
}

var errAccessCooldown = errors.New("please wait before making another request")

func accessError(w http.ResponseWriter, err error) {
	code := http.StatusServiceUnavailable
	if errors.Is(err, errAccessForbidden) || isNoRows(err) {
		code = http.StatusNotFound
	}
	if errors.Is(err, errAccessCooldown) {
		code = http.StatusTooManyRequests
	}
	http.Error(w, http.StatusText(code), code)
}
func authenticatedAccessDevice(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := security.VerifyDeviceToken(r.Header.Get("X-Device-ID"), jwtSecret(), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		http.Error(w, "invalid device token", http.StatusUnauthorized)
		return uuid.Nil, false
	}
	return id, true
}
func HandleDeviceCreateAccess(w http.ResponseWriter, r *http.Request) {
	device, ok := authenticatedAccessDevice(w, r)
	if !ok {
		return
	}
	limitBody(w, r, 4096)
	var b appAccessInput
	if json.NewDecoder(r.Body).Decode(&b) != nil || validateAccessInput(b) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	id, created, err := createAccess(r.Context(), device, b)
	if err != nil {
		accessError(w, err)
		return
	}
	raw, err := accessJSON(r.Context(), id)
	if err != nil {
		accessError(w, err)
		return
	}
	// Student responses omit resolver identity and incident/teacher-only metadata.
	writeJSON(w, http.StatusOK, studentAccessJSON(raw))
	if created {
		SafeGo(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = DispatchIncidentPushes(ctx)
		})
	}
}

func studentAccessJSON(raw json.RawMessage) map[string]any {
	var full map[string]any
	_ = json.Unmarshal(raw, &full)
	safe := map[string]any{}
	for _, key := range []string{"id", "student_id", "device_id", "package_name", "app_label", "status", "requested_duration", "created_at", "expires_at", "resolved_at"} {
		safe[key] = full[key]
	}
	if grant, ok := full["grant"].(map[string]any); ok {
		g := map[string]any{}
		for _, key := range []string{"id", "student_id", "device_id", "package_name", "expires_at", "status"} {
			g[key] = grant[key]
		}
		safe["grant"] = g
	}
	return safe
}

func resolveAccess(ctx context.Context, teacher teacherCtx, id uuid.UUID, action, duration string) error {
	return incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		var device uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT device_id FROM app_access_requests WHERE id=$1`, id).Scan(&device); err != nil {
			return err
		}
		student, err := accessDevice(ctx, tx, device, &teacher)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if err = expireDeviceAccess(ctx, tx, device, now); err != nil {
			return err
		}
		var status, pkg string
		var originalStudent, responsible uuid.UUID
		if err = tx.QueryRow(ctx, `SELECT status,package_name,student_id,responsible_teacher_id FROM app_access_requests WHERE id=$1`, id).Scan(&status, &pkg, &originalStudent, &responsible); err != nil {
			return err
		}
		if originalStudent != student {
			return errAccessForbidden
		}
		actor, role := auditActor(teacher)
		if action == "revoke" {
			tag, err := tx.Exec(ctx, `UPDATE app_access_grants SET revoked_at=$2 WHERE request_id=$1 AND revoked_at IS NULL AND expires_at>$2`, id, now)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				return accessAudit(ctx, tx, id, actor, role, "revoked", now)
			}
			return nil
		}
		if status != "pending" {
			return nil
		}
		if responsible != teacher.ID {
			return finishAccessRequest(ctx, tx, id, student, device, actor, "cancelled", role, now)
		}
		if action == "approve" {
			if _, err = accessPolicy(ctx, device, pkg); err != nil {
				if errors.Is(err, errAccessForbidden) {
					return finishAccessRequest(ctx, tx, id, student, device, actor, "cancelled", role, now)
				}
				return err
			}
			expires, err := accessExpiry(duration, now)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO app_access_grants(id,request_id,student_id,device_id,package_name,approved_by,granted_at,expires_at)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, uuid.New(), id, student, device, pkg, actor, now, expires)
			if err != nil {
				return err
			}
			return finishAccessRequest(ctx, tx, id, student, device, actor, "approved", role, now)
		}
		return finishAccessRequest(ctx, tx, id, student, device, actor, "denied", role, now)
	})
}

func HandleTeacherResolveAccess(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid id", 400)
		return
	}
	limitBody(w, r, 1024)
	var b appAccessInput
	if json.NewDecoder(r.Body).Decode(&b) != nil || !oneOf(b.Action, "approve", "deny", "revoke") {
		http.Error(w, "invalid action", 400)
		return
	}
	if b.Action == "approve" {
		if _, err = accessExpiry(b.Duration, time.Now()); err != nil {
			http.Error(w, "invalid duration", 400)
			return
		}
	}
	if err = resolveAccess(r.Context(), teacherFromCtx(r.Context()), id, b.Action, b.Duration); err != nil {
		accessError(w, err)
		return
	}
	raw, err := accessJSON(r.Context(), id)
	if err != nil {
		accessError(w, err)
		return
	}
	writeJSON(w, 200, raw)
	SafeGo(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var token *string
		if dbForContext(ctx).QueryRow(ctx, `SELECT d.push_token FROM devices d JOIN app_access_requests r ON r.device_id=d.id WHERE r.id=$1 AND d.removed_at IS NULL AND d.student_id=r.student_id`, id).Scan(&token) == nil && token != nil {
			_ = fcm.SendCommand(ctx, *token, map[string]string{"action": "app_access_checkin"})
		}
	})
}

func HandleTeacherListAccess(w http.ResponseWriter, r *http.Request) {
	// Expire before projecting so a notification opened at its deadline is read-only.
	if err := ExpireAppAccess(r.Context()); err != nil {
		accessError(w, err)
		return
	}
	t := teacherFromCtx(r.Context())
	args := []any{t.ID}
	query := accessProjection + `WHERE s.created_by=$1 AND d.student_id=r.student_id `
	if raw := r.URL.Query().Get("request"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			http.Error(w, "invalid id", 400)
			return
		}
		args = append(args, id)
		query += `AND r.id=$2 `
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		var err error
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > 100000 {
			http.Error(w, "invalid offset", 400)
			return
		}
	}
	args = append(args, offset)
	rows, err := dbForContext(r.Context()).Query(r.Context(), query+fmt.Sprintf(`ORDER BY (r.status='pending') DESC,EXISTS(SELECT 1 FROM app_access_grants g WHERE g.request_id=r.id AND g.revoked_at IS NULL AND g.expires_at>now()) DESC,r.created_at DESC,r.id DESC LIMIT 200 OFFSET $%d`, len(args)), args...)
	if err != nil {
		accessError(w, err)
		return
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var raw json.RawMessage
		if err = rows.Scan(&raw); err != nil {
			accessError(w, err)
			return
		}
		result = append(result, raw)
	}
	if err = rows.Err(); err != nil {
		accessError(w, err)
		return
	}
	writeJSONMeta(w, 200, result, map[string]any{"server_time": time.Now().UTC()})
}

// A fresh online check is the only source of Android bypass authority. Nothing
// in push payloads, request status, or a previously cached grant can authorize it.
func HandleDeviceAccessState(w http.ResponseWriter, r *http.Request) {
	device, ok := authenticatedAccessDevice(w, r)
	if !ok {
		return
	}
	pkg, err := appBlockPackageName(r.URL.Query().Get("package"))
	if err != nil {
		http.Error(w, "invalid package", 400)
		return
	}
	response := map[string]any{"allowed": false, "requests_allowed": false}
	err = incidentTransaction(r.Context(), func(ctx context.Context, tx sqlExecutor) error {
		student, err := accessDevice(ctx, tx, device, nil)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if err = expireDeviceAccess(ctx, tx, device, now); err != nil {
			return err
		}
		response["server_time"] = now
		response["student_id"] = student
		response["device_id"] = device
		_, policyErr := accessPolicy(ctx, device, pkg)
		if policyErr != nil && !errors.Is(policyErr, errAccessForbidden) {
			return policyErr
		}
		response["requests_allowed"] = policyErr == nil
		var raw json.RawMessage
		err = tx.QueryRow(ctx, accessProjection+`WHERE r.device_id=$1 AND r.student_id=$2 AND r.package_name=$3 ORDER BY r.created_at DESC LIMIT 1`, device, student, pkg).Scan(&raw)
		if err == nil {
			response["request"] = studentAccessJSON(raw)
		} else if !isNoRows(err) {
			return err
		}
		if policyErr != nil {
			return nil
		}
		var grantID uuid.UUID
		var expires time.Time
		err = tx.QueryRow(ctx, `SELECT g.id,g.expires_at FROM app_access_grants g JOIN app_access_requests r ON r.id=g.request_id JOIN users approver ON approver.id=g.approved_by
   JOIN users s ON s.id=g.student_id WHERE g.student_id=$1 AND g.device_id=$2 AND g.package_name=$3
   AND g.revoked_at IS NULL AND g.expires_at>$4 AND r.status='approved' AND approver.is_active AND s.created_by=r.responsible_teacher_id
   ORDER BY g.expires_at DESC LIMIT 1`, student, device, pkg, now).Scan(&grantID, &expires)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		response["allowed"] = true
		response["grant_id"] = grantID
		response["package_name"] = pkg
		response["expires_at"] = expires
		return nil
	})
	if err != nil {
		accessError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, response)
}

func accessPushText(ctx context.Context, tx sqlExecutor, incident uuid.UUID, locale string) (string, string, string, error) {
	var id uuid.UUID
	var name, label, duration, message string
	err := tx.QueryRow(ctx, `SELECT r.id,concat_ws(' ',s.name,s.surname),r.app_label,r.requested_duration,r.student_message FROM app_access_requests r JOIN users s ON s.id=r.student_id WHERE r.incident_id=$1`, incident).Scan(&id, &name, &label, &duration, &message)
	if err != nil {
		return "", "", "", err
	}
	title, body := formatAccessPush(locale, name, label, duration, message)
	return title, body, "/blocks?tab=requests&request=" + id.String(), nil
}

func deviceAccessDecisions(ctx context.Context, device uuid.UUID) ([]map[string]any, error) {
	rows, err := dbForContext(ctx).Query(ctx, accessProjection+`WHERE r.device_id=$1 AND d.student_id=r.student_id AND d.removed_at IS NULL
 AND r.status IN ('approved','denied') AND r.resolved_at>now()-interval '1 day' ORDER BY r.resolved_at DESC LIMIT 50`, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	decisions := []map[string]any{}
	for rows.Next() {
		var raw json.RawMessage
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		decisions = append(decisions, studentAccessJSON(raw))
	}
	return decisions, rows.Err()
}

func formatAccessPush(locale, name, label, duration, message string) (string, string) {
	durations := map[string]string{"10m": "10 minutes", "30m": "30 minutes", "1h": "1 hour", "day": "until end of day"}
	title := "App access requested"
	body := fmt.Sprintf("%s wants access to %s: %s", name, label, durations[duration])
	if locale == "tr" {
		durations = map[string]string{"10m": "10 dakika", "30m": "30 dakika", "1h": "1 saat", "day": "gün sonuna kadar"}
		title = "Uygulama erişimi istendi"
		body = fmt.Sprintf("%s, %s için erişim istiyor: %s", name, label, durations[duration])
	}
	if message != "" {
		body += "\n" + message
	}
	return title, body
}
