package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
)

type androidUpdatePolicy struct {
	LatestVersionCode  int64 `json:"latest_version_code"`
	MinimumVersionCode int64 `json:"minimum_version_code"`
}

// loadAndroidUpdatePolicy reads Core's optional remote-update policy. A
// missing policy is an intentional no-op; malformed values are logged and
// ignored so a bad deployment cannot block every Android client.
func loadAndroidUpdatePolicy() (*androidUpdatePolicy, error) {
	latest, latestSet, err := optionalVersionCode("ANDROID_LATEST_VERSION_CODE")
	if err != nil {
		return nil, err
	}
	minimum, minimumSet, err := optionalVersionCode("ANDROID_MINIMUM_VERSION_CODE")
	if err != nil {
		return nil, err
	}
	if !latestSet && !minimumSet {
		return nil, nil
	}
	if !latestSet {
		return nil, fmt.Errorf("ANDROID_LATEST_VERSION_CODE must be set when minimum policy is set")
	}
	if !minimumSet {
		minimum = 0
	}
	if minimum > latest {
		return nil, fmt.Errorf("ANDROID_MINIMUM_VERSION_CODE (%d) exceeds ANDROID_LATEST_VERSION_CODE (%d)", minimum, latest)
	}
	return &androidUpdatePolicy{
		LatestVersionCode:  latest,
		MinimumVersionCode: minimum,
	}, nil
}

func optionalVersionCode(name string) (int64, bool, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, false, fmt.Errorf("%s must be a non-negative integer", name)
	}
	return value, true, nil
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

	policy, err := loadAndroidUpdatePolicy()
	if err != nil {
		slog.Warn("android update policy is invalid; ignoring it", "err", err)
		writeJSON(w, http.StatusOK, nil)
		return
	}
	writeJSON(w, http.StatusOK, policy)
}
