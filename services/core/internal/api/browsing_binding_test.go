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
		{name: "bare canonical", domain: "reddit.com", root: "reddit.com", site: "reddit.com"},
		{name: "www canonical", domain: "www.reddit.com", root: "reddit.com", site: "reddit.com"},
		{name: "same-root asset", domain: "static.reddit.com", root: "reddit.com", site: "reddit.com", wantError: true},
		{name: "same-root api", domain: "api.reddit.com", root: "reddit.com", site: "reddit.com", wantError: true},
		{name: "support alias", domain: "cdn.redditstatic.com", root: "redditstatic.com", site: "reddit.com", wantError: true},
		{name: "youtube support alias", domain: "r1.googlevideo.com", root: "googlevideo.com", site: "youtube.com", wantError: true},
		{name: "wrong root", domain: "google.com", root: "reddit.com", site: "reddit.com", wantError: true},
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

func TestSanitizeBrowsingAttachmentPreservesCanonicalNavigation(t *testing.T) {
	metadata := &BrowsingActivityMetadata{
		RootDomain: "reddit.com",
		Site:       "reddit.com",
	}
	for _, domain := range []string{"reddit.com", "www.reddit.com"} {
		req := DnsLogRequest{Domain: domain, Browsing: metadata}
		if err := sanitizeBrowsingAttachment(&req); err != nil {
			t.Fatalf("valid navigation binding %q rejected: %v", domain, err)
		}
		if req.Browsing != metadata {
			t.Fatalf("valid navigation browsing metadata %q was stripped", domain)
		}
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

func TestSanitizeBrowsingAttachmentStripsSameRootAssetFromOrdinaryDns(t *testing.T) {
	req := DnsLogRequest{
		Domain: "static.reddit.com",
		Browsing: &BrowsingActivityMetadata{
			RootDomain: "reddit.com",
			Site:       "reddit.com",
		},
	}
	if err := sanitizeBrowsingAttachment(&req); err != nil {
		t.Fatalf("same-root ordinary DNS should be stripped, not rejected: %v", err)
	}
	if req.Browsing != nil {
		t.Fatal("same-root asset retained teacher-facing browsing metadata")
	}
}

func TestSanitizeBrowsingAttachmentRejectsBrowsingOnlySameRootAsset(t *testing.T) {
	req := DnsLogRequest{
		Domain:       "static.reddit.com",
		BrowsingOnly: true,
		Browsing: &BrowsingActivityMetadata{
			RootDomain: "reddit.com",
			Site:       "reddit.com",
		},
	}
	if err := sanitizeBrowsingAttachment(&req); err == nil {
		t.Fatal("expected same-root browsing-only rejection")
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

func TestSanitizeBrowsingAttachmentStripsSupportBinding(t *testing.T) {
	metadata := &BrowsingActivityMetadata{
		RootDomain: "redditstatic.com",
		Site:       "reddit.com",
	}
	req := DnsLogRequest{
		Domain:   "cdn.redditstatic.com",
		Browsing: metadata,
	}
	if err := sanitizeBrowsingAttachment(&req); err != nil {
		t.Fatalf("ordinary support DNS should be stripped, not rejected: %v", err)
	}
	if req.Browsing != nil {
		t.Fatal("support alias retained teacher-facing browsing metadata")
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
