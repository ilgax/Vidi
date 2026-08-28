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
// aliases accepted by Android may map that root to a different canonical site.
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

// browsingMetadataForDecision freezes the teacher-facing browsing decision at
// DNS-observation time, before the asynchronous log queue. Blocked queries are
// attempts, never successful visits. Cross-root support aliases remain useful
// Android-side cluster evidence but cannot themselves emit a visit: the proxy
// has a policy decision for the actual alias question, not a frozen decision for
// the canonical navigation host. Requiring RootDomain == Site deliberately
// favors false negatives while preventing later policy changes or a blocked
// canonical/www seed from escaping through an allowed support-domain query.
func browsingMetadataForDecision(
	decision policyDecision,
	browsing *browsingLogMetadata,
) *browsingLogMetadata {
	if browsing == nil || decision.blocked || browsing.RootDomain != browsing.Site {
		return nil
	}
	return browsing
}

// browsingMetadataEligibleForDelivery is the final proxy-side structural trust
// boundary. Production queueing already strips support-alias activities before
// enqueueing; repeat the same invariant here so no alternate caller can emit a
// cross-root teacher-facing visit.
func browsingMetadataEligibleForDelivery(domain string, browsing *browsingLogMetadata) bool {
	return browsingMetadataMatchesDNSQuestion(domain, browsing) &&
		(browsing == nil || browsing.RootDomain == browsing.Site)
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
