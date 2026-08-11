package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetClientIP_PrivatePeerUsesFirstForwardedIPv4(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "176.234.202.218, 10.0.0.1")

	if got := getClientIP(req); got != "176.234.202.218" {
		t.Fatalf("getClientIP() = %q, want the public IPv4 from the forwarded chain", got)
	}
}

func TestGetClientIP_PrivatePeerUsesFirstForwardedIPv6(t *testing.T) {
	for _, tt := range []struct {
		name   string
		remote string
		xff    string
		want   string
	}{
		{
			name:   "bare forwarded IPv6",
			remote: "172.17.0.2:54321",
			xff:    "2001:db8:85a3::8a2e:370:7334, 172.17.0.2",
			want:   "2001:db8:85a3::8a2e:370:7334",
		},
		{
			name:   "IPv6 remote with port",
			remote: "[fd00::1]:54321",
			xff:    "[2001:db8:abcd::1]:443, fd00::1",
			want:   "2001:db8:abcd::1",
		},
		{
			name:   "forwarded chain with spaces",
			remote: "10.0.0.1:443",
			xff:    "  2001:db8::99  ,  10.0.0.1  ",
			want:   "2001:db8::99",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
			req.RemoteAddr = tt.remote
			req.Header.Set("X-Forwarded-For", tt.xff)
			if got := getClientIP(req); got != tt.want {
				t.Fatalf("getClientIP() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetClientIP_SkipsMalformedForwardedEntries(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "not-an-ip, 176.234.202.218")

	if got := getClientIP(req); got != "176.234.202.218" {
		t.Fatalf("getClientIP() = %q, want 176.234.202.218 after skipping malformed entry", got)
	}
}

func TestGetClientIP_AllMalformedForwardedEntriesReturnEmpty(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "garbage,   ,;wat")

	if got := getClientIP(req); got != "" {
		t.Fatalf("getClientIP() = %q, want empty when every forwarded entry is malformed", got)
	}
}

func TestGetClientIP_UntrustedPublicPeerIgnoresForwardedHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "198.51.100.7:443"
	req.Header.Set("X-Forwarded-For", "6.6.6.6")

	if got := getClientIP(req); got != "198.51.100.7" {
		t.Fatalf("public peer must not honor spoofed X-Forwarded-For, got %q", got)
	}
}

func TestGetClientIP_MalformedRemoteAddrReturnsEmpty(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "not-an-address"
	req.Header.Set("X-Forwarded-For", "176.234.202.218")

	if got := getClientIP(req); got != "" {
		t.Fatalf("malformed RemoteAddr must not be combined with forwarded data, got %q", got)
	}
}
