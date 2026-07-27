package api

import (
	"net/http/httptest"
	"testing"
)

func TestNormalizedClientIP(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		value string
		want  string
	}{
		{name: "IPv4 with port", value: "203.0.113.1:443", want: "203.0.113.1"},
		{name: "IPv6 with port", value: "[2001:db8::1]:443", want: "2001:db8::1"},
		{name: "bare IPv6", value: "2001:db8::1", want: "2001:db8::1"},
		{name: "forwarded chain", value: "2001:db8::1, 10.0.0.2", want: "2001:db8::1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizedClientIP(tt.value); got != tt.want {
				t.Fatalf("normalizedClientIP(%q) = %q, want %q", tt.value, got, tt.want)
			}
		})
	}
}

func TestRequestClientIPTrustsForwardedHeaderOnlyFromProxy(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "10.0.0.0/8")

	trusted := httptest.NewRequest("GET", "/", nil)
	trusted.RemoteAddr = "10.0.0.2:1234"
	trusted.Header.Set("X-Forwarded-For", "203.0.113.10")
	if got := requestClientIP(trusted); got != "203.0.113.10" {
		t.Fatalf("trusted proxy IP = %q", got)
	}

	untrusted := httptest.NewRequest("GET", "/", nil)
	untrusted.RemoteAddr = "198.51.100.2:1234"
	untrusted.Header.Set("X-Forwarded-For", "203.0.113.99")
	if got := requestClientIP(untrusted); got != "198.51.100.2" {
		t.Fatalf("untrusted peer IP = %q", got)
	}
}
