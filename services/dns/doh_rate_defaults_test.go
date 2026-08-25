package main

import "testing"

func TestDNSRateLimitDefaultsAbsorbAppleStartupBursts(t *testing.T) {
	t.Setenv("DNS_RATE_LIMIT_RATE", "")
	t.Setenv("DNS_RATE_LIMIT_BURST", "")

	limiter := newTokenBucketLimiter(
		envFloat("DNS_RATE_LIMIT_RATE", defaultDNSRateLimitRate),
		envFloat("DNS_RATE_LIMIT_BURST", defaultDNSRateLimitBurst),
	)
	if limiter.rate != 50 || limiter.burst != 500 {
		t.Fatalf("default limiter = rate %.0f burst %.0f, want 50/500", limiter.rate, limiter.burst)
	}
}

func TestDNSRateLimitDefaultsRemainConfigurable(t *testing.T) {
	t.Setenv("DNS_RATE_LIMIT_RATE", "75")
	t.Setenv("DNS_RATE_LIMIT_BURST", "900")

	limiter := newTokenBucketLimiter(
		envFloat("DNS_RATE_LIMIT_RATE", defaultDNSRateLimitRate),
		envFloat("DNS_RATE_LIMIT_BURST", defaultDNSRateLimitBurst),
	)
	if limiter.rate != 75 || limiter.burst != 900 {
		t.Fatalf("configured limiter = rate %.0f burst %.0f, want 75/900", limiter.rate, limiter.burst)
	}
}
