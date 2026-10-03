package main

import (
	"encoding/json"
	"errors"
	"testing"
)

func runtimeValues(t *testing.T, values map[string]any) map[string]json.RawMessage {
	t.Helper()
	result := map[string]json.RawMessage{}
	for key, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		result[key] = raw
	}
	return result
}

func limiterLimits(l *tokenBucketLimiter) (float64, float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rate, l.burst
}

func restoreRuntimeDefaults(t *testing.T) {
	t.Cleanup(func() {
		applyRuntimeSettings(map[string]json.RawMessage{}, func(string) error { return nil })
	})
}

func TestRuntimeSettingsUpdateRateLimitsAndFallBack(t *testing.T) {
	restoreRuntimeDefaults(t)
	t.Setenv("DNS_PREAUTH_RATE_LIMIT_RATE", "3")
	dohLimiter.allow("device")
	applyRuntimeSettings(runtimeValues(t, map[string]any{
		"DNS_RATE_LIMIT_RATE":          20,
		"DNS_RATE_LIMIT_BURST":         40,
		"DNS_PREAUTH_RATE_LIMIT_BURST": 999, // out of range: environment/default applies
	}), func(string) error { return nil })

	if rate, burst := limiterLimits(dohLimiter); rate != 20 || burst != 40 {
		t.Fatalf("device limiter = %v/%v", rate, burst)
	}
	dohLimiter.mu.Lock()
	tokens := dohLimiter.buckets["device"].tokens
	dohLimiter.mu.Unlock()
	if tokens > 40 {
		t.Fatalf("existing bucket kept %v tokens above the new burst", tokens)
	}
	if rate, burst := limiterLimits(dohPreAuthLimiter); rate != 3 || burst != 20 {
		t.Fatalf("pre-auth limiter = %v/%v, want environment rate and default burst", rate, burst)
	}

	applyRuntimeSettings(map[string]json.RawMessage{}, func(string) error { return nil })
	if rate, burst := limiterLimits(dohLimiter); rate != defaultDNSRateLimitRate || burst != defaultDNSRateLimitBurst {
		t.Fatalf("device limiter after removal = %v/%v", rate, burst)
	}
}

func TestRuntimeUpstreamSwitchesOnlyAfterVerification(t *testing.T) {
	restoreRuntimeDefaults(t)
	saved := runtimeValues(t, map[string]any{"DNS_UPSTREAM": "https://9.9.9.9/dns-query"})

	applyRuntimeSettings(saved, func(string) error { return errors.New("no answer") })
	if got := currentUpstream(); got != upstream {
		t.Fatalf("unverified resolver applied: %s", got)
	}

	applyRuntimeSettings(saved, func(string) error { return nil })
	if got := currentUpstream(); got != "https://9.9.9.9/dns-query" {
		t.Fatalf("verified resolver not applied: %s", got)
	}

	applyRuntimeSettings(map[string]json.RawMessage{}, func(string) error { return nil })
	if got := currentUpstream(); got != upstream {
		t.Fatalf("removing the saved resolver kept %s", got)
	}
}
