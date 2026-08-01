package categorydata

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
)

// ParseFeed accepts the upstream formats documented by Block List Project:
// hosts, plain domains, AdGuard rules, and dnsmasq server/address rules.
// Invalid candidate names are errors; comments and empty lines are ignored.
func ParseFeed(r io.Reader, format string) ([]string, error) {
	seen := make(map[string]struct{})
	if err := forEachFeedDomain(r, format, func(domain string) error {
		seen[domain] = struct{}{}
		return nil
	}); err != nil {
		return nil, err
	}
	result := make([]string, 0, len(seen))
	for domain := range seen {
		result = append(result, domain)
	}
	return sortStrings(result), nil
}

func forEachFeedDomain(r io.Reader, format string, visit func(string) error) error {
	if format == "" {
		format = "auto"
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "!") {
			continue
		}
		candidates, skip, err := parseLine(line, strings.ToLower(format))
		if err != nil {
			return fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if skip {
			continue
		}
		for _, candidate := range candidates {
			domain, err := NormalizeDomain(candidate)
			if err != nil {
				continue
			}
			if err := visit(domain); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read feed: %w", err)
	}
	return nil
}

func parseLine(line, format string) ([]string, bool, error) {
	if strings.HasPrefix(line, "@@") {
		return nil, true, nil
	}

	switch format {
	case "hosts":
		return parseHostsLine(line)
	case "domains":
		return parsePlainLine(line)
	case "adguard":
		return parseAdGuardLine(line)
	case "dnsmasq":
		return parseDNSMasqLine(line)
	case "auto":
		return parseAutoLine(line)
	default:
		return nil, false, fmt.Errorf("unsupported feed format %q", format)
	}
}

func parseHostsLine(line string) ([]string, bool, error) {
	fields := strings.Fields(strings.SplitN(line, "#", 2)[0])
	if len(fields) == 0 {
		return nil, true, nil
	}
	if len(fields) == 1 {
		return []string{fields[0]}, false, nil
	}
	if !isHostAddress(fields[0]) {
		return nil, false, fmt.Errorf("hosts entry has invalid address %q", fields[0])
	}
	return fields[1:], false, nil
}

func parsePlainLine(line string) ([]string, bool, error) {
	field := strings.Fields(strings.SplitN(line, "#", 2)[0])
	if len(field) == 0 {
		return nil, true, nil
	}
	return []string{field[0]}, false, nil
}

func parseAdGuardLine(line string) ([]string, bool, error) {
	if !strings.HasPrefix(line, "||") {
		return nil, false, fmt.Errorf("unsupported AdGuard rule")
	}
	body := strings.TrimPrefix(line, "||")
	if idx := strings.IndexAny(body, "^$/|"); idx >= 0 {
		body = body[:idx]
	}
	if body == "" {
		return nil, false, fmt.Errorf("empty AdGuard domain")
	}
	return []string{body}, false, nil
}

func parseDNSMasqLine(line string) ([]string, bool, error) {
	for _, prefix := range []string{"server=/", "address=/"} {
		if strings.HasPrefix(line, prefix) {
			body := strings.TrimPrefix(line, prefix)
			parts := strings.Split(body, "/")
			if len(parts) < 2 || len(parts[0]) == 0 {
				return nil, false, fmt.Errorf("empty dnsmasq domain")
			}
			return parts[:len(parts)-1], false, nil
		}
	}
	return nil, false, fmt.Errorf("unsupported dnsmasq rule")
}

func parseAutoLine(line string) ([]string, bool, error) {
	switch {
	case strings.HasPrefix(line, "||"):
		return parseAdGuardLine(line)
	case strings.HasPrefix(line, "server=/"), strings.HasPrefix(line, "address=/"):
		return parseDNSMasqLine(line)
	}
	fields := strings.Fields(strings.SplitN(line, "#", 2)[0])
	if len(fields) > 0 && isHostAddress(fields[0]) {
		return parseHostsLine(line)
	}
	return parsePlainLine(line)
}

func isHostAddress(value string) bool {
	return value == "0.0.0.0" || value == "127.0.0.1" || value == "::" || value == "::1" || value == "0:0:0:0:0:0:0:0"
}

func sortStrings(values []string) []string {
	sort.Strings(values)
	return values
}
