package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"core/internal/db"
)

type androidUpdatePolicy struct {
	LatestVersionCode  int64 `json:"latest_version_code"`
	MinimumVersionCode int64 `json:"minimum_version_code"`
}

type androidUpdatePolicySettings struct {
	LatestRelease      *string
	LatestVersionCode  *int64
	MinimumVersionCode int64
}

const androidUpdatePolicySettingsQuery = `
SELECT
    COALESCE((SELECT value::text FROM system_settings WHERE key = 'android_latest_release'), ''),
    COALESCE((SELECT value::text FROM system_settings WHERE key = 'android_latest_version_code'), ''),
    COALESCE((SELECT value::text FROM system_settings WHERE key = 'android_minimum_version_code'), '')`

// readAndroidUpdatePolicySettings reads the shared runtime settings table on
// every request. The deployment owns the latest release/code pair; the dev
// dashboard owns only the minimum code.
func readAndroidUpdatePolicySettings(ctx context.Context, pool db.DB) (androidUpdatePolicySettings, error) {
	if pool == nil {
		return androidUpdatePolicySettings{}, fmt.Errorf("database pool is unavailable")
	}

	var latestReleaseRaw, latestVersionRaw, minimumVersionRaw string
	if err := pool.QueryRow(ctx, androidUpdatePolicySettingsQuery).Scan(
		&latestReleaseRaw, &latestVersionRaw, &minimumVersionRaw,
	); err != nil {
		return androidUpdatePolicySettings{}, fmt.Errorf("read android update settings: %w", err)
	}

	settings := androidUpdatePolicySettings{}
	if strings.TrimSpace(latestReleaseRaw) != "" {
		var release *string
		if err := json.Unmarshal([]byte(latestReleaseRaw), &release); err != nil || release == nil || strings.TrimSpace(*release) == "" {
			return androidUpdatePolicySettings{}, fmt.Errorf("android_latest_release is malformed")
		}
		settings.LatestRelease = release
	}

	if strings.TrimSpace(latestVersionRaw) != "" {
		versionCode, err := parseAndroidVersionCode(latestVersionRaw, "android_latest_version_code")
		if err != nil {
			return androidUpdatePolicySettings{}, err
		}
		settings.LatestVersionCode = &versionCode
	}

	if strings.TrimSpace(minimumVersionRaw) != "" {
		versionCode, err := parseAndroidVersionCode(minimumVersionRaw, "android_minimum_version_code")
		if err != nil {
			return androidUpdatePolicySettings{}, err
		}
		settings.MinimumVersionCode = versionCode
	}

	return settings, nil
}

func parseAndroidVersionCode(raw, key string) (int64, error) {
	var value *int64
	if err := json.Unmarshal([]byte(raw), &value); err != nil || value == nil || *value < 0 {
		return 0, fmt.Errorf("%s is malformed", key)
	}
	return *value, nil
}

// loadAndroidUpdatePolicy keeps the small no-argument helper used by unit
// tests while the request handler uses the request context directly.
func loadAndroidUpdatePolicy() (*androidUpdatePolicy, error) {
	return loadAndroidUpdatePolicyFrom(context.Background(), db.Pool)
}

// loadAndroidUpdatePolicyFrom reads Core's optional remote-update policy. A
// missing latest release is an intentional no-op; malformed or contradictory
// values are ignored by the device endpoint so a bad setting cannot block
// every Android client.
func loadAndroidUpdatePolicyFrom(ctx context.Context, pool db.DB) (*androidUpdatePolicy, error) {
	settings, err := readAndroidUpdatePolicySettings(ctx, pool)
	if err != nil {
		return nil, err
	}
	if settings.LatestVersionCode == nil {
		if settings.MinimumVersionCode != 0 {
			return nil, fmt.Errorf("minimum Android version is configured without a latest production version")
		}
		return nil, nil
	}
	if settings.MinimumVersionCode > *settings.LatestVersionCode {
		return nil, fmt.Errorf("android_minimum_version_code (%d) exceeds android_latest_version_code (%d)", settings.MinimumVersionCode, *settings.LatestVersionCode)
	}
	return &androidUpdatePolicy{
		LatestVersionCode:  *settings.LatestVersionCode,
		MinimumVersionCode: settings.MinimumVersionCode,
	}, nil
}

// HandleDeviceUpdatePolicy returns only version metadata and uses the same
// signed X-Device-ID authentication as check-in and Play Integrity.
func HandleDeviceUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	_, status, message := authenticatedDeviceToken(r)
	if status != 0 {
		http.Error(w, message, status)
		return
	}
	w.Header().Set("Cache-Control", "no-store")

	policy, err := loadAndroidUpdatePolicyFrom(r.Context(), dbForContext(r.Context()))
	if err != nil {
		slog.Warn("android update policy is invalid; ignoring it", "err", err)
		writeJSON(w, http.StatusOK, nil)
		return
	}
	writeJSON(w, http.StatusOK, policy)
}
