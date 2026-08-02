package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDNSResourceContract(t *testing.T) {
	root := filepath.Join("..", "..")
	dockerfile := readResource(t, filepath.Join(root, "services", "dns", "Dockerfile"))
	production := readResource(t, filepath.Join(root, "docker-compose.yml"))
	development := readResource(t, filepath.Join(root, "docker-compose.dev.yml"))

	for _, required := range []string{
		"RUN go run ./cmd/category-index -manifest data/manifest.json -output /tmp/categories.db -fetch",
		"RUN go run ./cmd/category-index -manifest data/manifest.json -output /tmp/categories.db -verify",
		"COPY --from=builder /tmp/categories.db /app/data/categories.db",
	} {
		if !strings.Contains(dockerfile, required) {
			t.Fatalf("Dockerfile is missing %q", required)
		}
	}

	dnsProduction := serviceBlock(production, "dns")
	for _, required := range []string{
		"CATEGORY_INDEX_PATH: /app/data/categories.db",
		"wget --spider -q http://localhost:8053/health || exit 1",
		"start_period: 60s",
		"memory: 256M",
	} {
		if !strings.Contains(dnsProduction, required) {
			t.Fatalf("production DNS resource contract is missing %q", required)
		}
	}

	dnsDevelopment := serviceBlock(development, "dns")
	if !strings.Contains(dnsDevelopment, "memory: 256M") {
		t.Fatal("development DNS resource contract is missing the 256M limit")
	}
}

func readResource(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func serviceBlock(config, service string) string {
	start := strings.Index(config, "\n  "+service+":")
	if start < 0 {
		return ""
	}
	start++
	rest := config[start:]
	next := regexp.MustCompile(`\n  [A-Za-z0-9_-]+:`).FindStringIndex(rest[1:])
	if next == nil {
		return rest
	}
	return rest[:next[0]+1]
}
