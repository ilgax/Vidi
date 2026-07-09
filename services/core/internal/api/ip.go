package api

import (
	"net"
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
