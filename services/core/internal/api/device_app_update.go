package api

import (
	"context"
	"log/slog"
	"net/http"
)

// deviceAppUpdate tells the dashboard which Vidi build an Android device runs
// and how it compares with the release policy. Old clients already report
// their version inside protection_health, so no client change is needed.
type deviceAppUpdate struct {
	Version           string  `json:"version,omitempty"`
	VersionCode       int64   `json:"version_code,omitempty"`
	LatestRelease     *string `json:"latest_release,omitempty"`
	LatestVersionCode *int64  `json:"latest_version_code,omitempty"`
	// current, outdated (below latest), required (below the minimum) or
	// unknown (no reported version or no published release).
	Status string `json:"status"`
	// Build a developer restricted this device to reach; DNS answers only
	// the update path until then.
	RestrictedVersionCode *int64 `json:"restricted_version_code,omitempty"`
}

// loadDeviceAppUpdateSettings reads the release policy once per response.
// A failure only hides the comparison; device reads never fail because of it.
func loadDeviceAppUpdateSettings(ctx context.Context) *androidUpdatePolicySettings {
	settings, err := readAndroidUpdatePolicySettings(ctx, dbForContext(ctx))
	if err != nil {
		slog.Warn("device app version: update policy unavailable", "err", err)
		return nil
	}
	return &settings
}

func classifyAndroidAppVersion(versionCode int64, settings *androidUpdatePolicySettings) string {
	if versionCode <= 0 || settings == nil || settings.LatestVersionCode == nil {
		return "unknown"
	}
	if settings.MinimumVersionCode > 0 && versionCode < settings.MinimumVersionCode {
		return "required"
	}
	if versionCode < *settings.LatestVersionCode {
		return "outdated"
	}
	return "current"
}

func attachAndroidAppUpdate(d *deviceResponse, settings *androidUpdatePolicySettings) {
	if d.Platform != "android" || d.RemovedAt != nil {
		return
	}
	update := &deviceAppUpdate{RestrictedVersionCode: d.updateRestrictedVersionCode}
	if d.ProtectionHealth != nil && d.ProtectionHealth.VPNRecovery != nil {
		update.Version = d.ProtectionHealth.VPNRecovery.AppVersion
		update.VersionCode = int64(d.ProtectionHealth.VPNRecovery.VersionCode)
	}
	if update.VersionCode <= 0 && d.Integrity != nil {
		update.VersionCode = d.Integrity.VersionCode
	}
	if settings != nil {
		update.LatestRelease = settings.LatestRelease
		update.LatestVersionCode = settings.LatestVersionCode
	}
	update.Status = classifyAndroidAppVersion(update.VersionCode, settings)
	// Builds that predate version reporting check in without one. They are
	// older than every build that reports, so they must not hide as unknown.
	if update.VersionCode <= 0 && settings != nil && settings.LatestVersionCode != nil &&
		(d.ProtectionHealthReportedAt != nil || d.LastManagementCheckin != nil) {
		update.Status = "outdated"
		if settings.MinimumVersionCode > 0 {
			update.Status = "required"
		}
	}
	d.AppUpdate = update
}

type updateRestrictionRequest struct {
	Restricted *bool `json:"restricted"`
}

// HandleTeacherSetUpdateRestriction lets a developer restrict an Android
// device to the update path until it reports the current latest build.
func HandleTeacherSetUpdateRestriction(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	if t.Role != "dev" {
		http.Error(w, "dev role required", http.StatusForbidden)
		return
	}
	deviceID, ok := deviceIDParam(w, r)
	if !ok {
		return
	}
	var request updateRestrictionRequest
	if err := decodeSingleJSON(r, &request); err != nil || request.Restricted == nil {
		http.Error(w, "restricted is required", http.StatusBadRequest)
		return
	}

	pool := dbForContext(r.Context())
	var target *int64
	if *request.Restricted {
		settings, err := readAndroidUpdatePolicySettings(r.Context(), pool)
		if err != nil {
			slog.Error("update restriction: read update policy failed", "err", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		if settings.LatestVersionCode == nil || *settings.LatestVersionCode <= 0 {
			http.Error(w, "no published Android release to update to", http.StatusConflict)
			return
		}
		target = settings.LatestVersionCode
	}

	tag, err := pool.Exec(r.Context(),
		`UPDATE devices SET update_restricted_version_code = $1
		 WHERE id = $2 AND platform = 'android' AND removed_at IS NULL`,
		target, deviceID)
	if err != nil {
		slog.Error("update restriction: write failed", "device_id", deviceID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if tag.RowsAffected() == 0 {
		http.Error(w, "enrolled Android device not found", http.StatusNotFound)
		return
	}
	notifyDNSPolicyChanged(r.Context())

	action := "device_update_restriction_cleared"
	if target != nil {
		action = "device_update_restriction_set"
	}
	actorID, actorRole := auditActor(t)
	auditEventWithDB(r.Context(), pool, actorID.String(), actorRole, action, "device", deviceID.String())

	writeJSON(w, http.StatusOK, map[string]any{"restricted_version_code": target})
}

// clearReachedUpdateRestriction lifts a restriction as soon as the device's
// persisted health reports the target build, and wakes DNS to drop it.
func clearReachedUpdateRestriction(ctx context.Context, deviceID string) {
	tag, err := dbForContext(ctx).Exec(ctx,
		`UPDATE devices SET update_restricted_version_code = NULL
		 WHERE id = $1 AND update_restricted_version_code IS NOT NULL
		   AND COALESCE((protection_health->'vpn_recovery'->>'version_code')::bigint, 0) >= update_restricted_version_code`,
		deviceID)
	if err != nil {
		slog.Warn("checkin: update restriction lift failed", "device_id", deviceID, "err", err)
		return
	}
	if tag.RowsAffected() > 0 {
		slog.Info("Update restriction lifted", "event_type", "device.update_restriction_lifted", "device_id", deviceID)
		notifyDNSPolicyChanged(ctx)
	}
}
