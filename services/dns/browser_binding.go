package main

import "encoding/json"

var browsingSupportRootToSite = map[string]string{
	"redditstatic.com": "reddit.com",
	"redd.it":          "reddit.com",
	"ytimg.com":        "youtube.com",
	"googlevideo.com":  "youtube.com",
}

// browsingMetadataMatchesDNSQuestion binds client-provided browsing metadata to
// the DNS question that the proxy actually parsed. Canonical-site queries must
// name their own registrable root; only the same small, explicit support-domain
// aliases accepted by Android may map a different root to the canonical site.
func browsingMetadataMatchesDNSQuestion(domain string, browsing *browsingLogMetadata) bool {
	if browsing == nil {
		return true
	}
	actualRoot := rootDomain(domain)
	if actualRoot == "" || actualRoot == "." || browsing.RootDomain != actualRoot {
		return false
	}
	expectedSite := actualRoot
	if canonicalSite, ok := browsingSupportRootToSite[actualRoot]; ok {
		expectedSite = canonicalSite
	}
	return browsing.Site == expectedSite
}

// browsingMetadataForDecision keeps blocked policy attempts out of the
// successful-visit stream. The blocked raw DNS event is still logged with its
// policy reason; only teacher-facing browsing-cluster metadata is suppressed.
func browsingMetadataForDecision(
	decision policyDecision,
	browsing *browsingLogMetadata,
) *browsingLogMetadata {
	if decision.blocked {
		return nil
	}
	return browsing
}

// MarshalJSON is the final proxy-side trust boundary before a DNS observation
// leaves for Core. Invalid browsing metadata is stripped while ordinary raw DNS
// diagnostics remain deliverable. Browsing-only messages intentionally retain
// BrowsingOnly=true; with Browsing removed, Core permanently rejects that
// malformed activity instead of converting it into a raw duplicate.
func (payload logPayload) MarshalJSON() ([]byte, error) {
	type plainLogPayload logPayload
	sanitized := payload
	if sanitized.Browsing != nil &&
		!browsingMetadataMatchesDNSQuestion(sanitized.Domain, sanitized.Browsing) {
		sanitized.Browsing = nil
	}
	return json.Marshal(plainLogPayload(sanitized))
}
