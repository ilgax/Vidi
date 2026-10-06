package api

import (
	"context"
	"log/slog"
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
	update := &deviceAppUpdate{}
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
