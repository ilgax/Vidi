package categorydata

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedManifestCoversAllFrozenFeeds(t *testing.T) {
	manifestPath := filepath.Join("..", "data", "manifest.json")
	manifest, raw, err := ReadManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateManifest(manifest); err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || ManifestSHA256(raw) == "" {
		t.Fatal("manifest hash was not produced")
	}
	if len(manifest.Categories) != len(frozenCatalog) {
		t.Fatalf("manifest categories = %d, want %d", len(manifest.Categories), len(frozenCatalog))
	}
	for _, entry := range manifest.Categories {
		if !isHex(entry.SHA256, 64) || entry.DomainCount <= 0 {
			t.Fatalf("category %q lacks a pinned hash/count: %+v", entry.ID, entry)
		}
		if entry.License != AttributionLicense || entry.DatasetVersion != manifest.DatasetVersion || entry.Revision != manifest.UpstreamRevision {
			t.Fatalf("category %q attribution/version drift: %+v", entry.ID, entry)
		}
		if !strings.Contains(entry.SourceURL, "/"+manifest.UpstreamRevision+"/") {
			t.Fatalf("category %q source is not immutable: %s", entry.ID, entry.SourceURL)
		}
		parsed, err := ParseFeed(strings.NewReader("example.com\nexample.com\n"), entry.Format)
		if err != nil || len(parsed) != 1 || parsed[0] != "example.com" {
			t.Fatalf("category %q parser %q failed: %v %v", entry.ID, entry.Format, parsed, err)
		}
	}
}

func TestParserAcceptsSupportedUpstreamSyntaxes(t *testing.T) {
	tests := []struct {
		name   string
		format string
		input  string
		want   string
	}{
		{name: "hosts", format: "hosts", input: "0.0.0.0 Example.COM # comment\n:: bücher.example.\n", want: "[example.com xn--bcher-kva.example]"},
		{name: "domains", format: "domains", input: "Example.COM\nexample.com\n", want: "[example.com]"},
		{name: "adguard", format: "adguard", input: "||Example.COM^\n", want: "[example.com]"},
		{name: "dnsmasq", format: "dnsmasq", input: "server=/Example.COM/\n", want: "[example.com]"},
		{name: "dnsmasq-multiple", format: "dnsmasq", input: "address=/One.EXAMPLE/Two.EXAMPLE/0.0.0.0\n", want: "[one.example two.example]"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ParseFeed(strings.NewReader(test.input), test.format)
			if err != nil || strings.TrimSpace(strings.TrimSuffix(string(mustJSON(got)), "\n")) != test.want {
				t.Fatalf("parsed = %v err=%v, want %s", got, err, test.want)
			}
		})
	}
}

func TestNormalizeRejectsIPAndInvalidNames(t *testing.T) {
	for _, input := range []string{"192.0.2.1", "*.example.com", "bad_name.example", "https://example.com", "singlelabel"} {
		if _, err := NormalizeDomain(input); err == nil {
			t.Errorf("NormalizeDomain(%q) accepted invalid suffix", input)
		}
	}
}

func mustJSON(value any) []byte {
	// Keep the test's exact expected representation compact without introducing
	// a second parser assertion; this helper is only used for deterministic text.
	if len(value.([]string)) == 1 {
		return []byte("[" + value.([]string)[0] + "]")
	}
	return []byte("[" + strings.Join(value.([]string), " ") + "]")
}

func TestManifestFileIsRepositoryOwned(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "data", "manifest.json")); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateManifestRejectsLargeCountChangeWithoutOverride(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "feeds")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := DefaultManifest("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "fixture")
	for index := range manifest.Categories {
		manifest.Categories[index].DomainCount = 1
		manifest.Categories[index].SHA256 = strings.Repeat("0", 64)
		content := "example.com\n"
		if manifest.Categories[index].ID == "abuse" {
			content += "second.example\n"
		}
		if err := os.WriteFile(filepath.Join(sourceDir, manifest.Categories[index].ID+".txt"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifestPath := filepath.Join(root, "manifest.json")
	if err := WriteManifest(manifestPath, manifest); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateManifest(context.Background(), manifestPath, manifest.UpstreamRevision, "fixture", FeedSourceOptions{SourceDir: sourceDir}, false); err == nil {
		t.Fatal("large normalized count change was accepted without override")
	}
	current, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(original) != string(current) {
		t.Fatal("manifest changed after a rejected large count update")
	}
}
