package api

import (
	"fmt"
	"strings"
)

var browsingSupportRootToSite = map[string]string{
	"redditstatic.com": "reddit.com",
	"redd.it":          "reddit.com",
	"ytimg.com":        "youtube.com",
	"googlevideo.com":  "youtube.com",
}

func browsingQuestionIsNavigationHost(domain, site string) bool {
	hostname := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	return hostname != "" && (hostname == site || hostname == "www."+site)
}

// validateBrowsingQuestionBinding independently binds teacher-facing browsing
// metadata to the raw DNS question delivered by the proxy. The question's
// registrable root must equal the canonical site, and the exact question must
// be either that bare site or www.site. Same-root assets/API hosts and explicit
// cross-root support aliases are classification evidence only and cannot emit a
// teacher-facing visit. Known support roots are rejected even if a caller tries
// to relabel the support domain itself as the canonical site.
func validateBrowsingQuestionBinding(domain string, metadata *BrowsingActivityMetadata) error {
	if metadata == nil {
		return nil
	}
	actualRoot, ok := normalizedRegistrableDomain(domain)
	if !ok || actualRoot != metadata.RootDomain {
		return fmt.Errorf("browsing root does not match DNS question")
	}
	if _, supportAlias := browsingSupportRootToSite[actualRoot]; supportAlias {
		return fmt.Errorf("browsing support-domain question cannot emit a visit")
	}
	if metadata.RootDomain != metadata.Site || actualRoot != metadata.Site {
		return fmt.Errorf("browsing site does not match canonical DNS root")
	}
	if !browsingQuestionIsNavigationHost(domain, metadata.Site) {
		return fmt.Errorf("browsing DNS question is not a navigation hostname")
	}
	return nil
}

// sanitizeBrowsingAttachment is the shared Core trust boundary used before any
// DNS persistence path. Ordinary raw DNS remains useful diagnostics even when
// a client supplies mismatched teacher-facing metadata, so those attachments
// are stripped. Browsing-only messages have no raw diagnostic purpose and are
// permanently rejected when their metadata is not bound to an allowed bare/www
// navigation question. Blocked DNS represents an attempted navigation rather
// than a successful visit, so a normal blocked log never persists browsing.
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
