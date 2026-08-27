package api

import "testing"

func TestValidateBrowsingQuestionBinding(t *testing.T) {
	tests := []struct {
		name      string
		domain    string
		root      string
		site      string
		wantError bool
	}{
		{name: "canonical", domain: "www.reddit.com", root: "reddit.com", site: "reddit.com"},
		{name: "support alias", domain: "cdn.redditstatic.com", root: "redditstatic.com", site: "reddit.com"},
		{name: "youtube support alias", domain: "r1.googlevideo.com", root: "googlevideo.com", site: "youtube.com"},
		{name: "wrong root", domain: "google.com", root: "reddit.com", site: "reddit.com", wantError: true},
		{name: "wrong support target", domain: "redditstatic.com", root: "redditstatic.com", site: "arbitrary.com", wantError: true},
		{name: "support pretending canonical", domain: "redditstatic.com", root: "redditstatic.com", site: "redditstatic.com", wantError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			metadata := &BrowsingActivityMetadata{RootDomain: test.root, Site: test.site}
			err := validateBrowsingQuestionBinding(test.domain, metadata)
			if test.wantError && err == nil {
				t.Fatal("expected binding rejection")
			}
			if !test.wantError && err != nil {
				t.Fatalf("valid binding rejected: %v", err)
			}
		})
	}
}

func TestValidateBrowsingQuestionBindingAllowsMissingMetadata(t *testing.T) {
	if err := validateBrowsingQuestionBinding("google.com", nil); err != nil {
		t.Fatalf("raw DNS without browsing metadata was rejected: %v", err)
	}
}

func TestSanitizeBrowsingAttachmentStripsMismatchFromOrdinaryDns(t *testing.T) {
	req := DnsLogRequest{
		Domain: "google.com",
		Browsing: &BrowsingActivityMetadata{
			RootDomain: "reddit.com",
			Site:       "reddit.com",
		},
	}
	if err := sanitizeBrowsingAttachment(&req); err != nil {
		t.Fatalf("ordinary DNS mismatch should be stripped, not rejected: %v", err)
	}
	if req.Browsing != nil {
		t.Fatal("mismatched browsing metadata was not stripped")
	}
}

func TestSanitizeBrowsingAttachmentRejectsBrowsingOnlyMismatch(t *testing.T) {
	req := DnsLogRequest{
		Domain:       "google.com",
		BrowsingOnly: true,
		Browsing: &BrowsingActivityMetadata{
			RootDomain: "reddit.com",
			Site:       "reddit.com",
		},
	}
	if err := sanitizeBrowsingAttachment(&req); err == nil {
		t.Fatal("expected browsing-only mismatch rejection")
	}
}

func TestSanitizeBrowsingAttachmentPreservesValidSupportBinding(t *testing.T) {
	metadata := &BrowsingActivityMetadata{
		RootDomain: "redditstatic.com",
		Site:       "reddit.com",
	}
	req := DnsLogRequest{
		Domain:   "cdn.redditstatic.com",
		Browsing: metadata,
	}
	if err := sanitizeBrowsingAttachment(&req); err != nil {
		t.Fatalf("valid support binding rejected: %v", err)
	}
	if req.Browsing != metadata {
		t.Fatal("valid support browsing metadata was stripped")
	}
}

func TestSanitizeBrowsingAttachmentStripsBlockedVisitMetadata(t *testing.T) {
	req := DnsLogRequest{
		Domain:  "reddit.com",
		Blocked: true,
		Browsing: &BrowsingActivityMetadata{
			RootDomain: "reddit.com",
			Site:       "reddit.com",
		},
	}
	if err := sanitizeBrowsingAttachment(&req); err != nil {
		t.Fatalf("blocked raw DNS should keep diagnostics: %v", err)
	}
	if req.Browsing != nil {
		t.Fatal("blocked DNS retained successful-visit browsing metadata")
	}
}
