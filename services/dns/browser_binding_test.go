package main

import (
	"encoding/json"
	"testing"
)

func TestBrowsingMetadataMatchesDNSQuestion(t *testing.T) {
	tests := []struct {
		name     string
		domain   string
		root     string
		site     string
		expected bool
	}{
		{name: "canonical", domain: "www.reddit.com", root: "reddit.com", site: "reddit.com", expected: true},
		{name: "same-root asset", domain: "static.reddit.com", root: "reddit.com", site: "reddit.com", expected: true},
		{name: "support alias", domain: "cdn.redditstatic.com", root: "redditstatic.com", site: "reddit.com", expected: true},
		{name: "youtube support alias", domain: "r1.googlevideo.com", root: "googlevideo.com", site: "youtube.com", expected: true},
		{name: "wrong root", domain: "google.com", root: "reddit.com", site: "reddit.com", expected: false},
		{name: "wrong support target", domain: "redditstatic.com", root: "redditstatic.com", site: "arbitrary.com", expected: false},
		{name: "support pretending canonical", domain: "redditstatic.com", root: "redditstatic.com", site: "redditstatic.com", expected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			metadata := &browsingLogMetadata{RootDomain: test.root, Site: test.site}
			if got := browsingMetadataMatchesDNSQuestion(test.domain, metadata); got != test.expected {
				t.Fatalf("binding result = %v, want %v", got, test.expected)
			}
		})
	}
}

func TestBrowsingQuestionIsNavigationHost(t *testing.T) {
	tests := []struct {
		name     string
		domain   string
		site     string
		expected bool
	}{
		{name: "bare", domain: "reddit.com", site: "reddit.com", expected: true},
		{name: "www", domain: "www.reddit.com", site: "reddit.com", expected: true},
		{name: "normalized www", domain: " WWW.Reddit.COM. ", site: "reddit.com", expected: true},
		{name: "same-root asset", domain: "static.reddit.com", site: "reddit.com", expected: false},
		{name: "same-root api", domain: "api.reddit.com", site: "reddit.com", expected: false},
		{name: "support alias", domain: "redditstatic.com", site: "reddit.com", expected: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := browsingQuestionIsNavigationHost(test.domain, test.site); got != test.expected {
				t.Fatalf("navigation-host result = %v, want %v", got, test.expected)
			}
		})
	}
}

func TestBrowsingMetadataForDecisionSuppressesBlockedAttempts(t *testing.T) {
	metadata := &browsingLogMetadata{RootDomain: "reddit.com", Site: "reddit.com"}
	if got := browsingMetadataForDecision("www.reddit.com", policyDecision{blocked: true, reason: "manual"}, metadata); got != nil {
		t.Fatal("blocked DNS decision retained successful-visit metadata")
	}
}

func TestBrowsingMetadataForDecisionPreservesAllowedCanonicalVisits(t *testing.T) {
	metadata := &browsingLogMetadata{RootDomain: "reddit.com", Site: "reddit.com"}
	for _, domain := range []string{"reddit.com", "www.reddit.com"} {
		if got := browsingMetadataForDecision(domain, policyDecision{}, metadata); got != metadata {
			t.Fatalf("allowed canonical DNS decision stripped browsing metadata for %q", domain)
		}
	}
}

func TestBrowsingMetadataForDecisionSuppressesSameRootAssetsBeforeDedup(t *testing.T) {
	metadata := &browsingLogMetadata{RootDomain: "reddit.com", Site: "reddit.com"}
	for _, domain := range []string{"static.reddit.com", "api.reddit.com"} {
		if got := browsingMetadataForDecision(domain, policyDecision{}, metadata); got != nil {
			t.Fatalf("same-root non-navigation question %q survived pre-dedup browsing filtering", domain)
		}
	}
}

func TestBrowsingMetadataForDecisionSuppressesCrossRootSupportAliases(t *testing.T) {
	tests := []struct {
		domain   string
		metadata *browsingLogMetadata
	}{
		{domain: "cdn.redditstatic.com", metadata: &browsingLogMetadata{RootDomain: "redditstatic.com", Site: "reddit.com"}},
		{domain: "redd.it", metadata: &browsingLogMetadata{RootDomain: "redd.it", Site: "reddit.com"}},
		{domain: "i.ytimg.com", metadata: &browsingLogMetadata{RootDomain: "ytimg.com", Site: "youtube.com"}},
		{domain: "r1.googlevideo.com", metadata: &browsingLogMetadata{RootDomain: "googlevideo.com", Site: "youtube.com"}},
	}
	for _, test := range tests {
		if got := browsingMetadataForDecision(test.domain, policyDecision{}, test.metadata); got != nil {
			t.Fatalf("support alias %q -> %q emitted teacher-facing browsing metadata", test.metadata.RootDomain, test.metadata.Site)
		}
	}
}

func TestAllowedCanonicalDecisionIsFrozenBeforeSerialization(t *testing.T) {
	metadata := &browsingLogMetadata{
		Classification: "browsing",
		RootDomain:     "reddit.com",
		Site:           "reddit.com",
	}
	frozen := browsingMetadataForDecision("www.reddit.com", policyDecision{}, metadata)
	if frozen == nil {
		t.Fatal("allowed canonical visit was not frozen at observation time")
	}
	payload := logPayload{
		MessageID: "message-frozen",
		DeviceID:  "device-1",
		Domain:    "www.reddit.com",
		Browsing:  frozen,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Browsing *browsingLogMetadata `json:"browsing"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Browsing == nil {
		t.Fatalf("serialization re-evaluated or stripped a frozen allowed visit: %s", encoded)
	}
}

func TestLogPayloadMarshalKeepsBareAndWWWNavigationQuestions(t *testing.T) {
	for _, domain := range []string{"reddit.com", "www.reddit.com"} {
		payload := logPayload{
			MessageID: "message-navigation",
			DeviceID:  "device-1",
			Domain:    domain,
			Browsing: &browsingLogMetadata{
				Classification: "browsing",
				RootDomain:     "reddit.com",
				Site:           "reddit.com",
			},
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			Browsing *browsingLogMetadata `json:"browsing"`
		}
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.Browsing == nil {
			t.Fatalf("navigation question %q was stripped: %s", domain, encoded)
		}
	}
}

func TestLogPayloadMarshalStripsSameRootSubdomainBrowsingMetadata(t *testing.T) {
	payload := logPayload{
		MessageID: "message-same-root",
		DeviceID:  "device-1",
		Domain:    "static.reddit.com",
		Browsing: &browsingLogMetadata{
			Classification: "browsing",
			RootDomain:     "reddit.com",
			Site:           "reddit.com",
		},
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["browsing"]; ok {
		t.Fatalf("same-root asset escaped the navigation-question invariant: %s", encoded)
	}
}

func TestLogPayloadMarshalStripsMismatchedBrowsingMetadata(t *testing.T) {
	payload := logPayload{
		MessageID: "message-1",
		DeviceID:  "device-1",
		Domain:    "google.com",
		Browsing: &browsingLogMetadata{
			Classification: "browsing",
			RootDomain:     "reddit.com",
			Site:           "reddit.com",
		},
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["browsing"]; ok {
		t.Fatalf("mismatched browsing metadata was serialized: %s", encoded)
	}
	if decoded["domain"] != "google.com" {
		t.Fatalf("raw DNS domain was not preserved: %s", encoded)
	}
}

func TestLogPayloadMarshalStripsValidSupportAliasBinding(t *testing.T) {
	payload := logPayload{
		MessageID: "message-2",
		DeviceID:  "device-1",
		Domain:    "cdn.redditstatic.com",
		Browsing: &browsingLogMetadata{
			Classification: "browsing",
			RootDomain:     "redditstatic.com",
			Site:           "reddit.com",
		},
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["browsing"]; ok {
		t.Fatalf("support alias escaped the canonical-question delivery invariant: %s", encoded)
	}
}

func TestInvalidBrowsingOnlyPayloadRemainsBrowsingOnlyAfterSanitization(t *testing.T) {
	payload := logPayload{
		MessageID:    "message-3",
		DeviceID:     "device-1",
		Domain:       "static.reddit.com",
		BrowsingOnly: true,
		Browsing: &browsingLogMetadata{
			Classification: "browsing",
			RootDomain:     "reddit.com",
			Site:           "reddit.com",
		},
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["browsing"]; ok {
		t.Fatalf("same-root browsing-only metadata was serialized: %s", encoded)
	}
	if decoded["browsing_only"] != true {
		t.Fatalf("browsing-only marker was lost: %s", encoded)
	}
}
