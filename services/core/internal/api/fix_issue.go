package api

import (
	"context"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// ── Public Fix Issue page + repair-job API ────────────────────────────────────
//
// This is the only student-facing iOS UI. The browser only talks to this
// page/API; it never communicates with NanoMDM. The page is deliberately
// minimal and shows nothing beyond Vidi health, Check Again / Fix Issue, and
// manual-instructions when user interaction is unavoidable.

// HandleFixIssuePage renders the Web Clip target for a repair token.
func HandleFixIssuePage(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	deviceID, ok, err := verifyRepairToken(token)
	if err != nil || !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	// Opening the page never spams APNs; only an explicit Fix Issue click does.
	state := healthyPageState(r.Context(), deviceID, token)
	renderFixIssuePage(w, state)
}

type fixIssuePageState struct {
	Status   string
	RepairID string
	Token    string
}

func healthyPageState(ctx context.Context, deviceID uuid.UUID, token string) fixIssuePageState {
	state := fixIssuePageState{Status: "checking", Token: token}
	var deviceStatus string
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT status FROM devices WHERE id = $1`, deviceID,
	).Scan(&deviceStatus); err != nil {
		return state
	}
	if deviceStatus == "removed" {
		state.Status = RepairStatusManagementRemoved
		return state
	}
	// Fresh cached state: if a recent ProfileList has verified every desired
	// profile, the page opens on the healthy view without any MDM traffic.
	if summaries, err := collectProfileSummaries(ctx, deviceID); err == nil {
		allCurrent := len(summaries) > 0
		for _, s := range summaries {
			if s.State != profileStateCurrent {
				allCurrent = false
				break
			}
		}
		if allCurrent {
			state.Status = "healthy"
			return state
		}
		state.Status = "checking"
	}
	// Otherwise the page opens in Checking state and the user can press Check
	// Again; no automatic command is issued on page load.
	return state
}

func renderFixIssuePage(w http.ResponseWriter, state fixIssuePageState) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self'")
	_ = fixIssueTemplate.Execute(w, state)
}

var fixIssueTemplate = template.Must(template.New("fix-issue").Funcs(template.FuncMap{
	"statusText": templateStatusText,
	"hintText":   templateHintText,
	"actionText": templateActionText,
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#0D1B2A">
<title>Vidi</title>
<link rel="stylesheet" href="/fix-issue/static/vidi.css">
</head>
<body>
<main id="vidi-app" class="card" data-repair-token="{{.Token}}" data-status="{{.Status}}">
  <div class="logo">Vidi</div>
  <div class="status" data-status="{{.Status}}">{{statusText .Status}}</div>
  <div class="hint">{{hintText .Status}}</div>
  <button id="action">{{actionText .Status}}</button>
  <div class="error" id="error"></div>
 </main>
<script src="/fix-issue/static/vidi.js" defer></script>
</body>
</html>
`))

// template helpers keep the page strings literal per spec; the status names
// map to the API statuses.
func templateStatusText(s string) string {
	switch s {
	case "healthy", "repaired":
		return "Everything is working"
	case "repairing", "checking":
		return "Checking…"
	case "manual_action_required":
		return "Action needed"
	case "device_unreachable":
		return "Device unreachable"
	case "management_removed":
		return "Monitoring removed"
	default:
		return "Issue detected"
	}
}

func templateHintText(s string) string {
	switch s {
	case "manual_action_required":
		return "Open Settings > General > VPN & Device Management > Vidi, then follow the shown action."
	case "device_unreachable":
		return "The device could not be reached. Try again in a few minutes."
	case "management_removed":
		return "Vidi monitoring was removed on this device. Ask your teacher for help."
	case "error":
		return "Something went wrong. Try again."
	default:
		return ""
	}
}

func templateActionText(s string) string {
	switch s {
	case "healthy", "repaired":
		return "Check Again"
	case "manual_action_required":
		return "Show Instructions"
	case "repairing", "checking":
		return "Checking…"
	default:
		return "Fix Issue"
	}
}

// fixIssueTokenFromRequest authenticates the repair capability header.
func fixIssueTokenFromRequest(r *http.Request) (uuid.UUID, bool, error) {
	token := r.Header.Get("X-Repair-Token")
	return verifyRepairToken(token)
}

func repairJobJSON(ctx context.Context, job repairJob) map[string]any {
	resp := map[string]any{
		"id":         job.ID.String(),
		"device_id":  job.DeviceID.String(),
		"status":     job.Status,
		"created_at": job.CreatedAt.UTC().Format(time.RFC3339),
		"updated_at": job.UpdatedAt.UTC().Format(time.RFC3339),
		"result":     job.Result,
	}
	if job.CompletedAt != nil {
		resp["completed_at"] = job.CompletedAt.UTC().Format(time.RFC3339)
	}
	return resp
}

// HandleFixIssueCreateJob starts a repair workflow for the caller's own
// device. Rate limiting is enforced by the middleware on this route.
func HandleFixIssueCreateJob(w http.ResponseWriter, r *http.Request) {
	deviceID, ok, err := fixIssueTokenFromRequest(r)
	if err != nil || !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	jobID, err := createRepairJob(ctx, deviceID)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if err := runRepairWorkflow(ctx, jobID, deviceID); err != nil {
		slog.Warn("fix issue: initial workflow failed", "job_id", jobID, "err", err)
	}
	job, err := loadRepairJob(ctx, jobID)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, repairJobJSON(ctx, job))
}

// HandleFixIssueGetJob returns repair progress for the caller's own device.
func HandleFixIssueGetJob(w http.ResponseWriter, r *http.Request) {
	deviceID, ok, err := fixIssueTokenFromRequest(r)
	if err != nil || !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	jobID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid job id", http.StatusBadRequest)
		return
	}
	job, err := loadRepairJob(r.Context(), jobID)
	if err != nil || job.DeviceID != deviceID {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if removed, removeErr := deviceManagementRemoved(r.Context(), deviceID); removeErr == nil && removed {
		job.Status = RepairStatusManagementRemoved
	} else if job.Status == RepairStatusRepairing && time.Since(job.UpdatedAt) > repairJobTimeout {
		job.Status = RepairStatusDeviceUnreachable
	}
	writeJSON(w, http.StatusOK, repairJobJSON(r.Context(), job))
}
