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
