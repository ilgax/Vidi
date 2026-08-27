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

func TestBrowsingMetadataForDecisionSuppressesBlockedAttempts(t *testing.T) {
	metadata := &browsingLogMetadata{RootDomain: "reddit.com", Site: "reddit.com"}
	if got := browsingMetadataForDecision(policyDecision{blocked: true, reason: "manual"}, metadata); got != nil {
		t.Fatal("blocked DNS decision retained successful-visit metadata")
	}
}

func TestBrowsingMetadataForDecisionPreservesAllowedVisits(t *testing.T) {
	metadata := &browsingLogMetadata{RootDomain: "reddit.com", Site: "reddit.com"}
	if got := browsingMetadataForDecision(policyDecision{}, metadata); got != metadata {
		t.Fatal("allowed DNS decision stripped browsing metadata")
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

func TestLogPayloadMarshalKeepsValidSupportBinding(t *testing.T) {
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
	var decoded struct {
		Browsing *browsingLogMetadata `json:"browsing"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Browsing == nil || decoded.Browsing.Site != "reddit.com" {
		t.Fatalf("valid support binding was stripped: %s", encoded)
	}
}

func TestInvalidBrowsingOnlyPayloadRemainsBrowsingOnlyAfterSanitization(t *testing.T) {
	payload := logPayload{
		MessageID:    "message-3",
		DeviceID:     "device-1",
		Domain:       "google.com",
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
		t.Fatalf("mismatched browsing-only metadata was serialized: %s", encoded)
	}
	if decoded["browsing_only"] != true {
		t.Fatalf("browsing-only marker was lost: %s", encoded)
	}
}
