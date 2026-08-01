package api

import (
	"encoding/json"
	"os"
	"testing"
)

func TestPinnedCategoryMetadataMatchesDNSManifest(t *testing.T) {
	raw, err := os.ReadFile("../../../dns/data/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		DatasetVersion   string `json:"dataset_version"`
		UpstreamRevision string `json:"upstream_revision"`
		Categories       []struct {
			ID          string `json:"id"`
			SourceURL   string `json:"source_url"`
			SHA256      string `json:"sha256"`
			DomainCount int    `json:"domain_count"`
			License     string `json:"license"`
		} `json:"categories"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.DatasetVersion != pinnedCategoryDatasetVersion || manifest.UpstreamRevision != pinnedCategoryDatasetRevision {
		t.Fatal("Core category dataset version or revision drifted from DNS manifest")
	}
	if len(manifest.Categories) != len(categoryCatalog) || len(pinnedCategoryFeeds) != len(categoryCatalog) {
		t.Fatal("Core category catalog size drifted from DNS manifest")
	}
	for _, entry := range manifest.Categories {
		metadata := pinnedCategoryDatasetMetadata(entry.ID)
		if metadata.URL != entry.SourceURL || metadata.SHA256 != entry.SHA256 || metadata.DomainCount != entry.DomainCount || metadata.License != entry.License {
			t.Fatalf("Core category metadata drifted for %s", entry.ID)
		}
	}
}
