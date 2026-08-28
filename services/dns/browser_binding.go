package main

import (
	"encoding/json"
	"strings"
)

var browsingSupportRootToSite = map[string]string{
	"redditstatic.com": "reddit.com",
	"redd.it":          "reddit.com",
	"ytimg.com":        "youtube.com",
	"googlevideo.com":  "youtube.com",
}

// browsingMetadataMatchesDNSQuestion binds client-provided browsing metadata to
// the DNS question that the proxy actually parsed. This remains a structural
// binding check: explicit support aliases may map their registrable root to the
// canonical site because Android may use them as local cluster evidence.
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

// browsingQuestionIsNavigationHost requires the DNS question that actually
// emits a teacher-facing visit to be one of the same strong navigation names
// Android permits to establish a cluster: the bare registrable site or www.site.
// Same-root assets/API hosts and cross-root support aliases may strengthen local
// classification, but they cannot turn a blocked navigation seed into a visit.
func browsingQuestionIsNavigationHost(domain, site string) bool {
	hostname := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	return hostname != "" && (hostname == site || hostname == "www."+site)
}

// browsingMetadataForDecision freezes the policy and structural result that
// belongs to the current DNS observation before raw-DNS deduplication and
// asynchronous queueing. Blocked queries are attempts, never successful visits.
// Same-root assets/API hosts and cross-root support aliases remain local Android
// evidence only; they are stripped before they can create a browsing-only queue
// item. Serialization repeats the structural check as defense in depth.
func browsingMetadataForDecision(
	domain string,
	decision policyDecision,
	browsing *browsingLogMetadata,
) *browsingLogMetadata {
	if browsing == nil || decision.blocked || !browsingMetadataEligibleForDelivery(domain, browsing) {
		return nil
	}
	return browsing
}

// browsingMetadataEligibleForDelivery is the final proxy-side structural trust
// boundary. Only a canonical bare/www DNS question may emit teacher-facing
// browsing metadata. This immutable check is safe to repeat during retries.
func browsingMetadataEligibleForDelivery(domain string, browsing *browsingLogMetadata) bool {
	if browsing == nil {
		return true
	}
	return browsingMetadataMatchesDNSQuestion(domain, browsing) &&
		browsing.RootDomain == browsing.Site &&
		browsingQuestionIsNavigationHost(domain, browsing.Site)
}

// MarshalJSON is deliberately policy-free. The policy result was frozen when
// the DNS observation was queued, so retries of one immutable message cannot
// change meaning when a teacher edits policy later. Invalid browsing metadata is
// stripped while ordinary raw DNS diagnostics remain deliverable. Browsing-only
// messages retain BrowsingOnly=true; with Browsing removed, Core permanently
// rejects that malformed activity instead of converting it into a raw duplicate.
func (payload logPayload) MarshalJSON() ([]byte, error) {
	type plainLogPayload logPayload
	sanitized := payload
	if sanitized.Browsing != nil &&
		!browsingMetadataEligibleForDelivery(sanitized.Domain, sanitized.Browsing) {
		sanitized.Browsing = nil
	}
	return json.Marshal(plainLogPayload(sanitized))
}
