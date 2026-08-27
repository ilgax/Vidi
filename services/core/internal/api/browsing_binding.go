package api

import "fmt"

var browsingSupportRootToSite = map[string]string{
	"redditstatic.com": "reddit.com",
	"redd.it":          "reddit.com",
	"ytimg.com":        "youtube.com",
	"googlevideo.com":  "youtube.com",
}

// validateBrowsingQuestionBinding independently binds teacher-facing browsing
// metadata to the raw DNS question delivered by the proxy. The metadata root
// must be the question's actual registrable domain; only the explicit support
// aliases used by Android may map that root to a different canonical site.
func validateBrowsingQuestionBinding(domain string, metadata *BrowsingActivityMetadata) error {
	if metadata == nil {
		return nil
	}
	actualRoot, ok := normalizedRegistrableDomain(domain)
	if !ok || actualRoot != metadata.RootDomain {
		return fmt.Errorf("browsing root does not match DNS question")
	}
	expectedSite := actualRoot
	if canonicalSite, ok := browsingSupportRootToSite[actualRoot]; ok {
		expectedSite = canonicalSite
	}
	if metadata.Site != expectedSite {
		return fmt.Errorf("browsing site does not match DNS question")
	}
	return nil
}

// sanitizeBrowsingAttachment is the shared Core trust boundary used before any
// DNS persistence path. Ordinary raw DNS remains useful diagnostics even when
// a client supplies mismatched teacher-facing metadata, so those attachments
// are stripped. Browsing-only messages have no raw diagnostic purpose and are
// permanently rejected when their metadata is not bound to the DNS question.
// Blocked DNS represents an attempted navigation rather than a successful
// visit, so a normal blocked log never persists a browsing activity attachment.
func sanitizeBrowsingAttachment(req *DnsLogRequest) error {
	if req == nil || req.Browsing == nil {
		return nil
	}
	if req.Blocked {
		if req.BrowsingOnly {
			return fmt.Errorf("blocked browsing-only DNS log")
		}
		req.Browsing = nil
		return nil
	}
	if err := validateBrowsingQuestionBinding(req.Domain, req.Browsing); err != nil {
		if req.BrowsingOnly {
			return err
		}
		req.Browsing = nil
	}
	return nil
}
