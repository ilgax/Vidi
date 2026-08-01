package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dns/categorydata"
)

const fixtureRevision = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestCategoryIndexSuffixSemanticsAndMultipleMatches(t *testing.T) {
	indexPath, manifestPath := writeCategoryFixture(t, map[string][]string{
		"malware":  {"bad.example"},
		"phishing": {"login.bad.example"},
	})
	index, err := openCategoryIndexWithManifest(indexPath, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.close() })

	matches, err := index.matches("deep.login.bad.example.")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(matches) != "[malware phishing]" {
		t.Fatalf("matches = %v", matches)
	}
	parent, err := index.matches("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(parent) != 0 {
		t.Fatalf("listed child classified registrable parent: %v", parent)
	}
}

func TestCategoryIndexBuildIsDeterministic(t *testing.T) {
	indexPath, manifestPath := writeCategoryFixture(t, map[string][]string{
		"malware":  {"bad.example", "child.bad.example"},
		"phishing": {"login.bad.example"},
	})
	secondPath := filepath.Join(t.TempDir(), "categories-second.db")
	options := categorydata.FeedSourceOptions{SourceDir: filepath.Join(filepath.Dir(manifestPath), "feeds")}
	if _, err := categorydata.BuildIndex(context.Background(), manifestPath, secondPath, options); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("identical feed inputs produced different category indexes")
	}
}

func TestCategoryIndexRejectsMissingCorruptAndMismatchedFiles(t *testing.T) {
	_, manifestPath := writeCategoryFixture(t, nil)
	if _, err := openCategoryIndexWithManifest(filepath.Join(t.TempDir(), "missing.db"), manifestPath); err == nil {
		t.Fatal("missing index accepted")
	}
	corrupt := filepath.Join(t.TempDir(), "corrupt.db")
	if err := os.WriteFile(corrupt, []byte("not a bolt database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openCategoryIndexWithManifest(corrupt, manifestPath); err == nil {
		t.Fatal("corrupt index accepted")
	}

	indexPath, manifestPath := writeCategoryFixture(t, nil)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(string(raw), `"schema_version": 1`, `"schema_version": 999`, 1)
	if err := os.WriteFile(manifestPath, []byte(modified), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openCategoryIndexWithManifest(indexPath, manifestPath); err == nil {
		t.Fatal("schema-mismatched manifest accepted")
	}
}

func writeCategoryFixture(t *testing.T, domains map[string][]string) (string, string) {
	t.Helper()
	root := t.TempDir()
	sourceDir := filepath.Join(root, "feeds")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, category := range categorydata.Catalog() {
		content := strings.Join(domains[category.ID], "\n")
		if content != "" {
			content += "\n"
		}
		if err := os.WriteFile(filepath.Join(sourceDir, category.ID+".txt"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifestPath := filepath.Join(root, "manifest.json")
	options := categorydata.FeedSourceOptions{SourceDir: sourceDir}
	if _, err := categorydata.UpdateManifest(
		context.Background(), manifestPath, fixtureRevision, "fixture", options, true,
	); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, "categories.db")
	if _, err := categorydata.BuildIndex(context.Background(), manifestPath, indexPath, options); err != nil {
		t.Fatal(err)
	}
	return indexPath, manifestPath
}
