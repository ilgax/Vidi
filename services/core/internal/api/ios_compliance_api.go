package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type iosComplianceAppView struct {
	IOSComplianceProjection
	Observation string `json:"observation"`
}
type iosComplianceView struct {
	RemediationEnabled bool                   `json:"remediation_enabled"`
	Mode               string                 `json:"mode"`
	Freshness          string                 `json:"freshness"`
	LastSuccessfulAt   *time.Time             `json:"last_successful_at"`
	Apps               []iosComplianceAppView `json:"apps"`
	SeedFingerprint    string                 `json:"seed_fingerprint,omitempty"`
}

func loadComplianceView(ctx context.Context, device uuid.UUID, developer bool) (iosComplianceView, error) {
	view := iosComplianceView{Mode: "detection_only", Freshness: "never_checked", Apps: []iosComplianceAppView{}}
	enabled, gateErr := remediationGate(ctx, device)
	if gateErr != nil {
		return view, gateErr
	}
	view.RemediationEnabled = enabled
	if enabled {
		view.Mode = "remediation"
	}
	now := time.Now().UTC()
	policy, _, err := compliancePolicy(ctx, device, now)
	if err != nil {
		return view, err
	}
	var generation, student uuid.UUID
	var due *time.Time
	var removed bool
	var visibility, fingerprint string
	var osVersion string
	err = dbForContext(ctx).QueryRow(ctx, `SELECT d.ios_enrollment_generation,d.student_id,d.removed_at IS NOT NULL,COALESCE(e.freshness,'never_checked'),e.last_success_at,e.due_since,COALESCE(e.visibility,'unknown'),COALESCE(e.seed_fingerprint,''),COALESCE(d.os_version,'')
 FROM devices d LEFT JOIN ios_compliance_enrollments e ON e.device_id=d.id AND e.generation=d.ios_enrollment_generation WHERE d.id=$1`, device).Scan(&generation, &student, &removed, &view.Freshness, &view.LastSuccessfulAt, &due, &visibility, &fingerprint, &osVersion)
	if err != nil {
		return view, err
	}
	apps, err := loadComplianceApps(ctx, device, generation)
	if err != nil {
		return view, err
	}
	for id, label := range policy {
		a := iosComplianceAppView{IOSComplianceProjection: IOSComplianceProjection{BundleID: id, DisplayName: label}, Observation: "unknown"}
		if stored := apps[id]; stored != nil && stored.Applies {
			a.IOSComplianceProjection = stored.IOSComplianceProjection
			a.Observation = stored.Observation
			if stored.Observation == "unknown" || stored.Observation == "installing" {
				view.Freshness = "unknown"
			}
		} else {
			view.Freshness = "unknown"
		}
		a.Remediation, err = loadRemediationProjection(ctx, device, generation, id)
		if err != nil {
			return view, err
		}
		view.Apps = append(view.Apps, a)
	}
	for id, app := range apps {
		if _, ok := policy[id]; ok {
			continue
		}
		rem, err := loadRemediationProjection(ctx, device, generation, id)
		if err != nil {
			return view, err
		}
		if rem == nil || rem.CompletedAt == nil || rem.CompletedAt.Before(now.Add(-30*24*time.Hour)) {
			continue
		}
		projection := app.IOSComplianceProjection
		projection.Remediation = rem
		view.Apps = append(view.Apps, iosComplianceAppView{IOSComplianceProjection: projection, Observation: app.Observation})
	}
	sort.Slice(view.Apps, func(i, j int) bool { return view.Apps[i].BundleID < view.Apps[j].BundleID })
	if visibility != "device" && len(policy) > 0 {
		view.Freshness = "limited_visibility"
	}
	for id := range policy {
		if !complianceCanProveAbsence(visibility, id, osVersion) {
			view.Freshness = "limited_visibility"
		}
	}
	if complianceOverdue(due, now) && len(policy) > 0 {
		view.Freshness = "overdue"
	}
	active, err := isStudentInActiveHoursAt(ctx, student, now)
	if err != nil {
		return view, err
	}
	if !active {
		view.Freshness = "outside_hours"
	}
	if len(policy) == 0 {
		view.Freshness = "no_restrictions"
	}
	if IsDevMode(ctx, device) {
		view.Freshness = "bypassed"
	}
	maintenance, err := IsMaintenanceMode(ctx)
	if err != nil {
		return view, err
	}
	if maintenance {
		view.Freshness = "bypassed"
	}
	if removed {
		view.Freshness = "monitoring_ended"
	}
	if developer {
		view.SeedFingerprint = fingerprint
	}
	return view, nil
}

func complianceDeveloper(r *http.Request) bool {
	t := teacherFromCtx(r.Context())
	return t.Role == "dev" && t.ActorRole == "dev" && t.ID == t.ActorID && r.Header.Get("X-Impersonate") == ""
}

// RequireTeacher runs first, so changing IPs cannot bypass the actor bucket.
func RateLimitIOSComplianceSecret(l Limiter) func(http.Handler) http.Handler {
	return rateLimitMiddleware(l, func(r *http.Request) string {
		return "compliance-secret:" + teacherFromCtx(r.Context()).ActorID.String()
	})
}

// HandleIOSCompliance returns no future times or recoverable secret material.
func HandleIOSCompliance(w http.ResponseWriter, r *http.Request) {
	device, _, _, ok := ownedIOSDevice(w, r, teacherFromCtx(r.Context()))
	if !ok {
		return
	}
	view, err := loadComplianceView(r.Context(), device, complianceDeveloper(r))
	if err != nil {
		http.Error(w, "app compliance unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

// HandleIOSComplianceSecret is an explicit POST after confirmation, never a GET
// or an overview field. Existing active-session/auth-version checks run first.
func HandleIOSComplianceSecret(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !complianceDeveloper(r) {
		http.Error(w, "non-impersonated developer required", http.StatusForbidden)
		return
	}
	// Authentication uses an explicit Bearer header, never ambient cookies.
	// Also reject browser requests from outside the existing origin allowlist.
	if !checkWSOrigin(r) {
		http.Error(w, "untrusted request origin", http.StatusForbidden)
		return
	}
	device, _, _, ok := ownedIOSDevice(w, r, teacherFromCtx(r.Context()))
	if !ok {
		return
	}
	limitBody(w, r, 1024)
	var request struct {
		Action    string `json:"action"`
		Confirmed bool   `json:"confirmed"`
	}
	if decodeSingleJSON(r, &request) != nil || !request.Confirmed || !oneOf(request.Action, "reveal", "rotate") {
		http.Error(w, "explicit prediction-risk confirmation required", http.StatusBadRequest)
		return
	}
	keys, err := loadComplianceKeys()
	if err != nil {
		http.Error(w, "compliance secret unavailable", http.StatusServiceUnavailable)
		return
	}
	var revealed string
	var times []time.Time
	err = withDBTransaction(r.Context(), func(tx sqlExecutor) error {
		var generation uuid.UUID
		var encrypted []byte
		var version string
		var slot *time.Time
		err := tx.QueryRow(r.Context(), `SELECT e.generation,e.seed_ciphertext,e.seed_key_version,e.slot_at FROM ios_compliance_enrollments e JOIN devices d ON d.id=e.device_id AND d.ios_enrollment_generation=e.generation WHERE e.device_id=$1 AND e.ended_at IS NULL AND d.removed_at IS NULL FOR UPDATE OF e`, device).Scan(&generation, &encrypted, &version, &slot)
		if err != nil {
			return err
		}
		if request.Action == "rotate" {
			ciphertext, fingerprint, err := keys.seal(device, generation)
			if err != nil {
				return err
			}
			_, err = tx.Exec(r.Context(), `UPDATE ios_compliance_enrollments SET seed_ciphertext=$3,seed_key_version=$4,seed_fingerprint=$5 WHERE device_id=$1 AND generation=$2`, device, generation, ciphertext, keys.active, fingerprint)
			if err != nil {
				return err
			}
		} else {
			seed, err := keys.open(device, generation, version, encrypted)
			if err != nil {
				return err
			}
			revealed = base64.StdEncoding.EncodeToString(seed)
			now := time.Now().UTC()
			if slot != nil && slot.After(now) {
				times = append(times, *slot)
			}
			for h := now.Unix()/3600 + 1; h <= now.Unix()/3600+3; h++ {
				times = append(times, complianceSlot(seed, generation, h))
			}
		}
		// Audit failure aborts reveal/rotation. Audit never contains seed or times.
		t := teacherFromCtx(r.Context())
		_, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_id,actor_role,action,target_type,target_id,details,created_at) VALUES($1,'dev',$2,'device',$3,'{"result":"success"}',now())`, t.ActorID.String(), "ios_compliance_seed_"+request.Action, device.String())
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "active compliance enrollment not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "compliance secret action unavailable", http.StatusServiceUnavailable)
		return
	}
	if request.Action == "rotate" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "rotated"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"seed": revealed, "future_slots": times})
}
