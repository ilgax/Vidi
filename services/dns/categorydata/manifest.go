package categorydata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	ManifestSchemaVersion = 1
	UpstreamRepository    = "https://github.com/blocklistproject/Lists"
	RawUpstreamBase       = "https://raw.githubusercontent.com/blocklistproject/Lists"
	AttributionLicense    = "Unlicense"
	AttributionURL        = "https://github.com/blocklistproject/Lists/blob/%s/LICENSE"
)

type Manifest struct {
	SchemaVersion      int                `json:"schema_version"`
	DatasetVersion     string             `json:"dataset_version"`
	UpstreamRepository string             `json:"upstream_repository"`
	UpstreamRevision   string             `json:"upstream_revision"`
	LicenseURL         string             `json:"license_url"`
	Categories         []ManifestCategory `json:"categories"`
}

type ManifestCategory struct {
	ID             string `json:"id"`
	Group          string `json:"group"`
	DatasetVersion string `json:"dataset_version"`
	Revision       string `json:"revision"`
	SourceURL      string `json:"source_url"`
	Format         string `json:"format"`
	SHA256         string `json:"sha256"`
	DomainCount    int    `json:"domain_count"`
	License        string `json:"license"`
}

type CountChange struct {
	ID       string  `json:"id"`
	Previous int     `json:"previous"`
	Current  int     `json:"current"`
	Ratio    float64 `json:"ratio"`
}

func DefaultManifest(revision, datasetVersion string) Manifest {
	if datasetVersion == "" {
		datasetVersion = "blocklistproject-" + revision
	}
	m := Manifest{
		SchemaVersion:      ManifestSchemaVersion,
		DatasetVersion:     datasetVersion,
		UpstreamRepository: UpstreamRepository,
		UpstreamRevision:   revision,
		LicenseURL:         fmt.Sprintf(AttributionURL, revision),
		Categories:         make([]ManifestCategory, 0, len(frozenCatalog)),
	}
	for _, category := range frozenCatalog {
		m.Categories = append(m.Categories, ManifestCategory{
			ID:             category.ID,
			Group:          category.Group,
			DatasetVersion: datasetVersion,
			Revision:       revision,
			SourceURL:      feedURL(revision, category.ID),
			Format:         "domains",
			License:        AttributionLicense,
		})
	}
	return m
}

func ReadManifest(path string) (Manifest, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, nil, err
	}
	var manifest Manifest
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, nil, fmt.Errorf("decode manifest: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return Manifest{}, nil, errors.New("manifest contains trailing JSON")
		}
		return Manifest{}, nil, fmt.Errorf("decode manifest trailing data: %w", err)
	}
	return manifest, raw, nil
}

func WriteManifest(path string, manifest Manifest) error {
	raw, err := CanonicalManifestBytes(manifest)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".manifest-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func CanonicalManifestBytes(manifest Manifest) ([]byte, error) {
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	return append(raw, '\n'), nil
}

func ManifestSHA256(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func ValidateManifest(manifest Manifest) error {
	return validateManifest(manifest, false)
}

func validateManifestShape(manifest Manifest) error {
	return validateManifest(manifest, true)
}

func validateManifest(manifest Manifest, allowPlaceholders bool) error {
	if manifest.SchemaVersion != ManifestSchemaVersion {
		return fmt.Errorf("unsupported manifest schema version %d", manifest.SchemaVersion)
	}
	if strings.TrimSpace(manifest.DatasetVersion) == "" {
		return errors.New("manifest dataset_version is required")
	}
	if manifest.UpstreamRepository != UpstreamRepository {
		return fmt.Errorf("unexpected upstream repository %q", manifest.UpstreamRepository)
	}
	if !isRevision(manifest.UpstreamRevision) {
		return fmt.Errorf("upstream_revision must be a 40-character immutable commit")
	}
	if manifest.LicenseURL != fmt.Sprintf(AttributionURL, manifest.UpstreamRevision) {
		return errors.New("manifest license_url is not pinned to the upstream revision")
	}
	if len(manifest.Categories) != len(frozenCatalog) {
		return fmt.Errorf("manifest has %d categories, want %d", len(manifest.Categories), len(frozenCatalog))
	}
	for index, expected := range frozenCatalog {
		entry := manifest.Categories[index]
		if entry.ID != expected.ID || entry.Group != expected.Group {
			return fmt.Errorf("category %d is %q/%q, want %q/%q", index, entry.ID, entry.Group, expected.ID, expected.Group)
		}
		if entry.DatasetVersion != manifest.DatasetVersion || entry.Revision != manifest.UpstreamRevision {
			return fmt.Errorf("category %q metadata does not match manifest version/revision", entry.ID)
		}
		if entry.License != AttributionLicense {
			return fmt.Errorf("category %q must carry %s attribution", entry.ID, AttributionLicense)
		}
		if entry.Format != "hosts" && entry.Format != "domains" && entry.Format != "adguard" && entry.Format != "dnsmasq" {
			return fmt.Errorf("category %q has unsupported format %q", entry.ID, entry.Format)
		}
		if entry.SourceURL != feedURL(manifest.UpstreamRevision, entry.ID) {
			return fmt.Errorf("category %q source URL is not pinned to the manifest revision", entry.ID)
		}
		if !allowPlaceholders && !isHex(entry.SHA256, 64) {
			return fmt.Errorf("category %q has invalid SHA-256", entry.ID)
		}
		if allowPlaceholders && entry.SHA256 != "" && !isHex(entry.SHA256, 64) {
			return fmt.Errorf("category %q has invalid SHA-256", entry.ID)
		}
		if entry.DomainCount < 0 {
			return fmt.Errorf("category %q has negative domain count", entry.ID)
		}
	}
	return nil
}

func isRevision(value string) bool {
	return isHex(value, 40)
}

func isHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

type FeedSourceOptions struct {
	SourceDir string
	Fetch     bool
	Client    *http.Client
}

func readFeed(ctx context.Context, entry ManifestCategory, options FeedSourceOptions) ([]byte, error) {
	if options.SourceDir != "" {
		data, err := os.ReadFile(filepath.Join(options.SourceDir, entry.ID+".txt"))
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return os.ReadFile(filepath.Join(options.SourceDir, "alt-version", entry.ID+"-nl.txt"))
	}
	if !options.Fetch {
		return nil, errors.New("feed source is not available without --fetch or --source-dir")
	}
	client := options.Client
	if client == nil {
		client = &http.Client{}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, entry.SourceURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create feed request: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", entry.ID, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %s", entry.ID, response.Status)
	}
	const maxFeedBytes = 256 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, maxFeedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", entry.ID, err)
	}
	if len(data) > maxFeedBytes {
		return nil, fmt.Errorf("feed %s exceeds %d-byte build limit", entry.ID, maxFeedBytes)
	}
	return data, nil
}

func UpdateManifest(ctx context.Context, path, revision, datasetVersion string, options FeedSourceOptions, allowLargeChange bool) ([]CountChange, error) {
	var manifest Manifest
	if existing, _, err := ReadManifest(path); err == nil {
		manifest = existing
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if revision == "" {
		revision = manifest.UpstreamRevision
	}
	if revision == "" {
		return nil, errors.New("upstream revision is required")
	}
	if datasetVersion == "" {
		datasetVersion = "blocklistproject-" + revision[:minInt(12, len(revision))]
	}
	if len(manifest.Categories) != len(frozenCatalog) {
		manifest = DefaultManifest(revision, datasetVersion)
	} else {
		manifest.SchemaVersion = ManifestSchemaVersion
		manifest.UpstreamRepository = UpstreamRepository
		manifest.UpstreamRevision = revision
		manifest.DatasetVersion = datasetVersion
		manifest.LicenseURL = fmt.Sprintf(AttributionURL, revision)
		for index, category := range frozenCatalog {
			manifest.Categories[index].ID = category.ID
			manifest.Categories[index].Group = category.Group
			manifest.Categories[index].DatasetVersion = datasetVersion
			manifest.Categories[index].Revision = revision
			manifest.Categories[index].SourceURL = feedURL(revision, category.ID)
			manifest.Categories[index].Format = "domains"
			manifest.Categories[index].License = AttributionLicense
		}
	}
	if err := validateManifestShape(manifest); err != nil {
		return nil, err
	}

	changes := make([]CountChange, 0, len(manifest.Categories))
	for index := range manifest.Categories {
		entry := &manifest.Categories[index]
		data, err := readFeed(ctx, *entry, options)
		if err != nil {
			return changes, err
		}
		domains, err := ParseFeed(strings.NewReader(string(data)), entry.Format)
		if err != nil {
			return changes, fmt.Errorf("parse %s: %w", entry.ID, err)
		}
		previous := entry.DomainCount
		current := len(domains)
		change := CountChange{ID: entry.ID, Previous: previous, Current: current}
		if previous == 0 {
			if current != 0 {
				change.Ratio = 1
			}
		} else {
			change.Ratio = float64(absInt(current-previous)) / float64(previous)
		}
		changes = append(changes, change)
		if change.Ratio > 0.20 && !allowLargeChange {
			return changes, fmt.Errorf("category %s count changed by %.2f%%; explicit manual override required", entry.ID, change.Ratio*100)
		}
		entry.SHA256 = sha256Bytes(data)
		entry.DomainCount = current
	}
	if err := ValidateManifest(manifest); err != nil {
		return changes, err
	}
	if err := WriteManifest(path, manifest); err != nil {
		return changes, err
	}
	return changes, nil
}

func sha256Bytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func feedURL(revision, category string) string {
	return RawUpstreamBase + "/" + revision + "/alt-version/" + category + "-nl.txt"
}
