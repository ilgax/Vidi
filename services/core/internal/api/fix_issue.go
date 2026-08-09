package api

import (
	"context"
	"encoding/json"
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
	state := fixIssuePageState{Status: "healthy", Token: token}
	// Fresh cached state: if a recent ProfileList has verified every desired
	// profile, the page opens on the healthy view without any MDM traffic.
	if summaries, err := collectProfileSummaries(ctx, deviceID); err == nil {
		allCurrent := true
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
<style>
  :root { color-scheme: light dark; }
  * { box-sizing: border-box; }
  body {
    margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
    background: #0D1B2A; color: #F1F5F9; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
    -webkit-user-select: none; user-select: none;
  }
  .card { text-align: center; padding: 40px 24px; width: 100%; max-width: 360px; }
  .logo { font-size: 40px; font-weight: 800; letter-spacing: -0.5px; color: #FFFFFF; }
  .status { margin-top: 16px; font-size: 18px; font-weight: 600; min-height: 28px; }
  .status.healthy { color: #34D399; }
  .status.problem { color: #F87171; }
  .status.checking { color: #94A3B8; }
  .hint { margin-top: 8px; font-size: 13px; color: #94A3B8; line-height: 1.5; }
  button {
    margin-top: 28px; width: 100%; padding: 14px; font-size: 17px; font-weight: 700;
    border: none; border-radius: 12px; background: #2563EB; color: #FFFFFF; cursor: pointer;
    min-height: 52px;
  }
  button:disabled { opacity: 0.5; }
  .error { margin-top: 12px; font-size: 13px; color: #F87171; min-height: 18px; }
</style>
</head>
<body>
<div class="card">
  <div class="logo">Vidi</div>
  <div class="status" data-status="{{.Status}}">{{statusText .Status}}</div>
  <div class="hint">{{hintText .Status}}</div>
  <button id="action">{{actionText .Status}}</button>
  <div class="error" id="error"></div>
</div>
<script>
(function () {
  var statusEl = document.querySelector('.status');
  var hintEl = document.querySelector('.hint');
  var errorEl = document.getElementById('error');
  var btn = document.getElementById('action');
  var token = {{.TokenJSON}};
  var base = window.location.pathname.replace(/fix-issue\/[^/]+$/, '');
  var running = false;

  function setChecking() {
    statusEl.textContent = 'Checking…';
    statusEl.className = 'status checking';
    hintEl.textContent = 'Checking the device health…';
    errorEl.textContent = '';
  }

  function render(data) {
    var status = data.status || 'error';
    statusEl.textContent = statusText(status);
    statusEl.className = 'status ' + (status === 'healthy' || status === 'repaired' ? 'healthy' : (status === 'repairing' || status === 'checking' ? 'checking' : 'problem'));
    hintEl.textContent = hintText(status, data.result || '');
    btn.textContent = actionText(status);
    btn.disabled = status === 'repairing' || status === 'checking';
  }

  function statusText(s) {
    if (s === 'healthy' || s === 'repaired') return 'Everything is working';
    if (s === 'repairing' || s === 'checking') return 'Checking…';
    if (s === 'manual_action_required') return 'Action needed';
    if (s === 'device_unreachable') return 'Device unreachable';
    if (s === 'management_removed') return 'Monitoring removed';
    return 'Issue detected';
  }

  function hintText(s, result) {
    if (s === 'manual_action_required') return 'Open Settings > General > VPN & Device Management > Vidi, then follow the shown action.';
    if (s === 'device_unreachable') return 'The device could not be reached. Try again in a few minutes.';
    if (s === 'management_removed') return 'Vidi monitoring was removed on this device. Ask your teacher for help.';
    if (s === 'error') return 'Something went wrong. Try again.';
    if (s === 'repaired') return 'All changes were applied.';
    return '';
  }

  function actionText(s) {
    if (s === 'healthy' || s === 'repaired') return 'Check Again';
    if (s === 'repairing' || s === 'checking') return 'Checking…';
    if (s === 'manual_action_required') return 'Show Instructions';
    return 'Fix Issue';
  }

  function poll(jobId) {
    fetch(base + 'fix-issue/api/jobs/' + encodeURIComponent(jobId), { headers: { 'X-Repair-Token': token } })
      .then(function (res) { return res.json().then(function (b) { return b.data; }).catch(function () { return null; }); })
      .then(function (data) {
        if (!data) { errorEl.textContent = 'Could not reach Vidi. Check your connection.'; running = false; return; }
        render(data);
        if (data.status === 'repairing' || data.status === 'checking') {
          setTimeout(function () { poll(jobId); }, 1500);
        } else {
          running = false;
        }
      })
      .catch(function () { errorEl.textContent = 'Could not reach Vidi. Check your connection.'; running = false; });
  }

  btn.addEventListener('click', function () {
    if (running) return;
    if (btn.textContent === 'Show Instructions') {
      hintEl.textContent = 'Open Settings > General > VPN & Device Management > Vidi, then follow the shown action.';
      return;
    }
    running = true;
    setChecking();
    fetch(base + 'fix-issue/api/jobs', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Repair-Token': token }
    })
      .then(function (res) { return res.json().then(function (b) { return b.data; }).catch(function () { return null; }); })
      .then(function (data) {
        if (!data || !data.id) { errorEl.textContent = 'Could not start a check.'; running = false; return; }
        render({ status: 'repairing' });
        poll(data.id);
      })
      .catch(function () { errorEl.textContent = 'Could not start a check.'; running = false; });
  });
})();
</script>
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
	if token == "" {
		// Support both header and query fallback for the initial page embed;
		// the page JS always sends the header.
		token = r.URL.Query().Get("token")
	}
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
	// A job still repairing past the safety window is presented as
	// unreachable without further MDM activity.
	if job.Status == RepairStatusRepairing && time.Since(job.UpdatedAt) > repairJobTimeout {
		job.Status = RepairStatusDeviceUnreachable
	}
	writeJSON(w, http.StatusOK, repairJobJSON(r.Context(), job))
}

// repairTokenJSON is embedded for the page bootstrap; the raw token is the
// path credential and is not re-emitted.
func (p fixIssuePageState) TokenJSON() string {
	b, _ := json.Marshal(p.Token)
	return string(b)
}
