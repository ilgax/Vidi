package api

import (
	"fmt"
	"os"
	"time"
)

// Device state thresholds. These are deliberately independent concepts:
//
//   - DNS silence measures DNS activity (last_dns_at) during monitored hours.
//   - Management offline measures real control contact (Android heartbeat /
//     iOS MDM contact), which DNS traffic must never refresh.
//
// Neither threshold ever produces a removal. A stale device becomes
// offline/silent, never removed.
const (
	dnsSilenceThresholdDefault    = 2 * time.Hour
	deviceOfflineThresholdDefault = 48 * time.Hour
)

var (
	// dnsSilenceDuration and deviceOfflineDuration are configurable per
	// environment, following the existing envInt() configuration convention.
	dnsSilenceDuration    = envDurationMinutes("DNS_SILENCE_MINUTES", int(dnsSilenceThresholdDefault/time.Minute))
	deviceOfflineDuration = envDurationHours("DEVICE_OFFLINE_HOURS", int(deviceOfflineThresholdDefault/time.Hour))
)

func envDurationMinutes(key string, defaultMinutes int) time.Duration {
	if v := os.Getenv(key); v != "" {
		var i int
		if _, err := fmt.Sscanf(v, "%d", &i); err == nil && i > 0 {
			return time.Duration(i) * time.Minute
		}
	}
	return time.Duration(defaultMinutes) * time.Minute
}

func envDurationHours(key string, defaultHours int) time.Duration {
	if v := os.Getenv(key); v != "" {
		var i int
		if _, err := fmt.Sscanf(v, "%d", &i); err == nil && i > 0 {
			return time.Duration(i) * time.Hour
		}
	}
	return time.Duration(defaultHours) * time.Hour
}
