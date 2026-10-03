package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// Server settings a developer edits in the dashboard. Admin owns validation
// (services/admin/app/core/runtime_settings.py) and stores every saved value
// in one system_settings row. DNS re-reads that row periodically and uses,
// per key, the saved value, else its environment value, else the built-in
// default. A saved value DNS cannot use falls back the same way.
const (
	runtimeSettingsKey     = "runtime_settings"
	runtimeSettingsRefresh = 30 * time.Second
)

// verifiedUpstream is a dashboard resolver that passed resolverPreflight; nil
// means the environment resolver in upstream applies.
var verifiedUpstream atomic.Pointer[string]

func currentUpstream() string {
	if saved := verifiedUpstream.Load(); saved != nil {
		return *saved
	}
	return upstream
}

type limiterSetting struct {
	limiter            *tokenBucketLimiter
	rateKey, burstKey  string
	rateDefault        float64
	burstDefault       float64
	rateMin, rateMax   float64
	burstMin, burstMax float64
}

func runtimeLimiterSettings() []limiterSetting {
	return []limiterSetting{
		{dohLimiter, "DNS_RATE_LIMIT_RATE", "DNS_RATE_LIMIT_BURST", defaultDNSRateLimitRate, defaultDNSRateLimitBurst, 0.1, 1000, 1, 5000},
		{dohPreAuthLimiter, "DNS_PREAUTH_RATE_LIMIT_RATE", "DNS_PREAUTH_RATE_LIMIT_BURST", 2, 20, 0.1, 100, 1, 200},
		{dohV2PreDBLimiter, "DNS_V2_PREDB_RATE_LIMIT_RATE", "DNS_V2_PREDB_RATE_LIMIT_BURST", 500, 2000, 100, 10000, 1000, 20000},
	}
}

func loadRuntimeSettings(ctx context.Context) (map[string]json.RawMessage, error) {
	values := map[string]json.RawMessage{}
	if dbPool == nil {
		return values, errors.New("database unavailable")
	}
	var raw json.RawMessage
	err := dbPool.QueryRow(ctx, `SELECT value FROM system_settings WHERE key = $1`, runtimeSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	return values, nil
}

func savedFloat(values map[string]json.RawMessage, key string, minimum, maximum, fallback float64) float64 {
	var value float64
	if raw, ok := values[key]; ok && json.Unmarshal(raw, &value) == nil && value >= minimum && value <= maximum {
		return value
	}
	return fallback
}

// applyRuntimeSettings updates rate limits in place and switches the resolver
// only after the new one answers a real query, so a typo cannot stop DNS.
func applyRuntimeSettings(values map[string]json.RawMessage, verify func(string) error) {
	for _, setting := range runtimeLimiterSettings() {
		setting.limiter.setLimits(
			savedFloat(values, setting.rateKey, setting.rateMin, setting.rateMax, envFloat(setting.rateKey, setting.rateDefault)),
			savedFloat(values, setting.burstKey, setting.burstMin, setting.burstMax, envFloat(setting.burstKey, setting.burstDefault)),
		)
	}

	var saved string
	if raw, ok := values["DNS_UPSTREAM"]; !ok || json.Unmarshal(raw, &saved) != nil || saved == "" || saved == upstream {
		if verifiedUpstream.Swap(nil) != nil {
			slog.Info("DNS upstream restored to the environment value")
		}
		return
	}
	if current := verifiedUpstream.Load(); current != nil && *current == saved {
		return
	}
	if err := verify(saved); err != nil {
		slog.Error("saved DNS upstream failed its check; keeping the current resolver", "err", err)
		return
	}
	verifiedUpstream.Store(&saved)
	slog.Info("DNS upstream switched to the saved value")
}

func refreshRuntimeSettings(ctx context.Context) {
	values, err := loadRuntimeSettings(ctx)
	if err != nil {
		slog.Warn("could not refresh server settings; keeping the last values", "err", err)
		return
	}
	applyRuntimeSettings(values, func(endpoint string) error {
		return resolverPreflight(endpoint, httpClient.Transport)
	})
}

func startRuntimeSettingsRefresh(ctx context.Context) {
	refreshRuntimeSettings(ctx)
	go func() {
		ticker := time.NewTicker(runtimeSettingsRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refreshRuntimeSettings(ctx)
			}
		}
	}()
}

// sentrySettings returns the saved Sentry environment and trace sample rate,
// or the given environment values when none are saved.
func sentrySettings(ctx context.Context, environment string, tracesSampleRate float64) (string, float64) {
	values, err := loadRuntimeSettings(ctx)
	if err != nil {
		return environment, tracesSampleRate
	}
	var saved string
	if raw, ok := values["SENTRY_ENVIRONMENT"]; ok && json.Unmarshal(raw, &saved) == nil && saved != "" {
		environment = saved
	}
	return environment, savedFloat(values, "SENTRY_TRACES_SAMPLE_RATE", 0, 1, tracesSampleRate)
}
