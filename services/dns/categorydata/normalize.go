package categorydata

import (
	"fmt"
	"net"
	"strings"

	"golang.org/x/net/idna"
)

// NormalizeDomain converts a feed or policy host to the canonical DNS suffix
// form used by the index. It deliberately rejects IP addresses and wildcard or
// URL syntax so a feed cannot broaden a suffix rule accidentally.
func NormalizeDomain(raw string) (string, error) {
	domain := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" || len(domain) > 253 {
		return "", fmt.Errorf("domain must be a non-empty host")
	}
	if strings.Contains(domain, "://") || strings.ContainsAny(domain, "/?#\\*\t\r\n ") {
		return "", fmt.Errorf("domain must be a hostname without URL or wildcard syntax")
	}
	if net.ParseIP(domain) != nil || strings.Contains(domain, ":") {
		return "", fmt.Errorf("IP addresses are not valid domain suffixes")
	}
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return "", fmt.Errorf("invalid IDNA domain: %w", err)
	}
	ascii = strings.ToLower(strings.TrimSuffix(ascii, "."))
	if ascii == "" || len(ascii) > 253 || !strings.Contains(ascii, ".") {
		return "", fmt.Errorf("domain must be a non-empty host")
	}
	labels := strings.Split(ascii, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("invalid domain label")
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", fmt.Errorf("invalid domain label")
			}
		}
	}
	return ascii, nil
}

// NormalizeQName accepts the DNS root for callers handling a valid root query;
// the root never matches a category suffix.
func NormalizeQName(raw string) (string, error) {
	if strings.TrimSpace(raw) == "." {
		return "", nil
	}
	return NormalizeDomain(raw)
}

func suffixes(domain string) []string {
	if domain == "" {
		return nil
	}
	result := make([]string, 0, strings.Count(domain, ".")+1)
	for current := domain; current != ""; {
		result = append(result, current)
		idx := strings.IndexByte(current, '.')
		if idx < 0 {
			break
		}
		current = current[idx+1:]
	}
	return result
}
