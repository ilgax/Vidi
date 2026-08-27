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
