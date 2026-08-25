package main

const (
	defaultDNSRateLimitRate  = 50.0
	defaultDNSRateLimitBurst = 500.0
)

// Apple devices can emit large parallel DNS bursts after boot, unlock, and
// network transitions. The legacy 10 q/s, burst-60 defaults could exhaust the
// device bucket, return HTTP 429, and trigger a retry storm that kept ordinary
// app DNS from recovering. Keep the limiter configurable, but use defaults that
// comfortably absorb normal Apple startup traffic while still bounding abuse.
func init() {
	dohLimiter = newTokenBucketLimiter(
		envFloat("DNS_RATE_LIMIT_RATE", defaultDNSRateLimitRate),
		envFloat("DNS_RATE_LIMIT_BURST", defaultDNSRateLimitBurst),
	)
}
