package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// Server settings a developer edits in the dashboard. Admin owns validation
// (services/admin/app/core/runtime_settings.py) and stores every saved value
// in one system_settings row. Core re-reads that row periodically and uses,
// per key, the saved value, else its environment value, else the built-in
// default. A saved value Core cannot use falls back the same way.
const (
	runtimeSettingsKey     = "runtime_settings"
	runtimeSettingsRefresh = 30 * time.Second
)

var savedRuntimeSettings atomic.Pointer[map[string]json.RawMessage]

func refreshRuntimeSettings(ctx context.Context) error {
	var raw json.RawMessage
	err := dbForContext(ctx).QueryRow(ctx, `SELECT value FROM system_settings WHERE key = $1`, runtimeSettingsKey).Scan(&raw)
	values := map[string]json.RawMessage{}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(raw, &values); err != nil {
			return err
		}
	}
	savedRuntimeSettings.Store(&values)
	return nil
}

// StartRuntimeSettingsRefresh loads saved settings once, then keeps them
// current. Until the first load succeeds every key uses its environment value.
func StartRuntimeSettingsRefresh(ctx context.Context) {
	load := func() {
		if err := refreshRuntimeSettings(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("could not refresh server settings; keeping the last values", "err", err)
		}
	}
	load()
	go func() {
		ticker := time.NewTicker(runtimeSettingsRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				load()
			}
		}
	}()
}

func savedRuntimeSetting(key string, target any) bool {
	values := savedRuntimeSettings.Load()
	if values == nil {
		return false
	}
	raw, ok := (*values)[key]
	return ok && json.Unmarshal(raw, target) == nil
}

func runtimeInt(key string, minimum, maximum int, fallback func() int) int {
	var value float64
	if savedRuntimeSetting(key, &value) && value == math.Trunc(value) && value >= float64(minimum) && value <= float64(maximum) {
		return int(value)
	}
	return fallback()
}

func runtimeString(key string, valid func(string) bool, fallback func() string) string {
	var value string
	if savedRuntimeSetting(key, &value) && valid(value) {
		return value
	}
	return fallback()
}

func maxWSConnsPerTeacher() int {
	return runtimeInt("MAX_WS_CONNS_PER_TEACHER", 1, 50, func() int {
		return envInt("MAX_WS_CONNS_PER_TEACHER", 5)
	})
}

func dnsSilenceDuration() time.Duration {
	return time.Duration(runtimeInt("DNS_SILENCE_MINUTES", 5, 10080, func() int {
		return int(envDurationMinutes("DNS_SILENCE_MINUTES", int(dnsSilenceThresholdDefault/time.Minute)) / time.Minute)
	})) * time.Minute
}

func deviceOfflineDuration() time.Duration {
	return time.Duration(runtimeInt("DEVICE_OFFLINE_HOURS", 1, 720, func() int {
		return int(envDurationHours("DEVICE_OFFLINE_HOURS", int(deviceOfflineThresholdDefault/time.Hour)) / time.Hour)
	})) * time.Hour
}

func schoolTimezoneName() string {
	return runtimeString("SCHOOL_TIMEZONE", func(name string) bool {
		_, err := time.LoadLocation(name)
		return name != "" && err == nil
	}, func() string {
		return strings.TrimSpace(os.Getenv("SCHOOL_TIMEZONE"))
	})
}

func expectedRunnerHostsSetting() string {
	return runtimeString("RUNNER_HEALTH_EXPECTED_HOSTS", func(raw string) bool {
		_, err := expectedRunnerHosts(raw)
		return err == nil
	}, func() string {
		return os.Getenv("RUNNER_HEALTH_EXPECTED_HOSTS")
	})
}

// SentrySettings returns the saved Sentry environment and trace sample rate,
// or the given environment values when none are saved. Sentry starts before
// the database is reachable, so main re-initializes it when these differ.
func SentrySettings(environment string, tracesSampleRate float64) (string, float64) {
	environment = runtimeString("SENTRY_ENVIRONMENT", func(value string) bool { return value != "" }, func() string { return environment })
	var rate float64
	if savedRuntimeSetting("SENTRY_TRACES_SAMPLE_RATE", &rate) && rate >= 0 && rate <= 1 {
		tracesSampleRate = rate
	}
	return environment, tracesSampleRate
}
