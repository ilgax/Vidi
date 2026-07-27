package api

import (
	"net"
	"net/http"
	"os"
	"strings"
)

// normalizedClientIP extracts one IP address from a peer address or forwarded
// header without corrupting IPv6 addresses that contain colons.
func normalizedClientIP(value string) string {
	value = strings.TrimSpace(strings.Split(value, ",")[0])
	if host, _, err := net.SplitHostPort(value); err == nil {
		return host
	}
	return strings.Trim(value, "[]")
}

func requestClientIP(r *http.Request) string {
	peerIP := normalizedClientIP(r.RemoteAddr)
	if !trustedProxyIP(peerIP) {
		return peerIP
	}
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		return normalizedClientIP(forwarded)
	}
	return peerIP
}

func trustedProxyIP(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}

	rawCIDRs := os.Getenv("TRUSTED_PROXY_CIDRS")
	if rawCIDRs == "" {
		rawCIDRs = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
	}
	for _, raw := range strings.Split(rawCIDRs, ",") {
		_, network, err := net.ParseCIDR(strings.TrimSpace(raw))
		if err == nil && network.Contains(parsed) {
			return true
		}
	}
	return false
}
