package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
)

type androidUpdatePolicyManagementResponse struct {
	LatestRelease      *string `json:"latest_release"`
	LatestVersionCode  *int64  `json:"latest_version_code"`
	MinimumVersionCode int64   `json:"minimum_version_code"`
}

type androidUpdatePolicySetRequest struct {
	MinimumVersionCode *int64 `json:"minimum_version_code"`
}

func androidUpdatePolicyManagementResponseFor(settings androidUpdatePolicySettings) androidUpdatePolicyManagementResponse {
	return androidUpdatePolicyManagementResponse{
		LatestRelease:      settings.LatestRelease,
		LatestVersionCode:  settings.LatestVersionCode,
		MinimumVersionCode: settings.MinimumVersionCode,
	}
}

// HandleTeacherGetAndroidUpdatePolicy returns deployment-owned latest metadata
// and the dev-owned minimum. It is deliberately separate from the device
// endpoint so enrolled clients cannot access management state.
func HandleTeacherGetAndroidUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	if teacherFromCtx(r.Context()).Role != "dev" {
		http.Error(w, "dev role required", http.StatusForbidden)
		return
	}

	settings, err := readAndroidUpdatePolicySettings(r.Context(), dbForContext(r.Context()))
	if err != nil {
		slog.Error("read Android update policy settings failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, androidUpdatePolicyManagementResponseFor(settings))
}

// HandleTeacherSetAndroidUpdatePolicy changes only the dashboard-owned
// minimum. The latest release and version code can only be written by the
// health-gated production deployment.
func HandleTeacherSetAndroidUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	if t.Role != "dev" {
		http.Error(w, "dev role required", http.StatusForbidden)
		return
	}

	var request androidUpdatePolicySetRequest
	if err := decodeSingleJSON(r, &request); err != nil || request.MinimumVersionCode == nil {
		http.Error(w, "minimum_version_code is required", http.StatusBadRequest)
		return
	}
	minimum := *request.MinimumVersionCode
	if minimum < 0 {
		http.Error(w, "minimum_version_code must be non-negative", http.StatusBadRequest)
		return
	}

	pool := dbForContext(r.Context())
	settings, err := readAndroidUpdatePolicySettings(r.Context(), pool)
	if err != nil {
		slog.Error("read Android update policy settings before update failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if settings.LatestVersionCode == nil && minimum > 0 {
		http.Error(w, "a positive minimum requires a known latest production version", http.StatusBadRequest)
		return
	}
	if settings.LatestVersionCode != nil && minimum > *settings.LatestVersionCode {
		http.Error(w, fmt.Sprintf("minimum_version_code cannot exceed latest_version_code (%d)", *settings.LatestVersionCode), http.StatusBadRequest)
		return
	}

	value, _ := json.Marshal(minimum)
	if _, err := pool.Exec(r.Context(),
		`INSERT INTO system_settings (key, value)
		 VALUES ('android_minimum_version_code', $1::json)
		 ON CONFLICT (key) DO UPDATE
		 SET value = EXCLUDED.value, updated_at = now()`,
		string(value),
	); err != nil {
		slog.Error("set Android minimum update version failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	actorID, actorRole := auditActor(t)
	auditEventWithDB(r.Context(), pool, actorID.String(), actorRole,
		"android_minimum_version_set", "system", "android_minimum_version_code")

	settings.MinimumVersionCode = minimum
	writeJSON(w, http.StatusOK, androidUpdatePolicyManagementResponseFor(settings))
}
