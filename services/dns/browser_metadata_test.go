package main

import (
	"net/http/httptest"
	"testing"
)

func TestBrowserMetadataFromHeadersAcceptsOnlyHighConfidenceCompleteBrowsing(t *testing.T) {
	req := httptest.NewRequest("POST", "/dns-query", nil)
	req.Header.Set(browserClassificationHeader, "browsing")
	req.Header.Set(browserConfidenceHeader, "94")
	req.Header.Set(browserForegroundPackageHeader, "com.android.chrome")
	req.Header.Set(browserForegroundObservedAtHeader, "1720000000100")
	req.Header.Set(browserRootDomainHeader, "reddit.com")
	req.Header.Set(browserSiteHeader, "reddit.com")
	req.Header.Set(browserClusterStartedAtHeader, "1720000000000")
	req.Header.Set(browserClusterQueryCountHeader, "4")

	metadata := browserMetadataFromHeaders(req)
	if metadata == nil {
		t.Fatal("expected confirmed browsing metadata")
	}
	if metadata.Site != "reddit.com" || metadata.ForegroundPackage != "com.android.chrome" || metadata.DNSQueryCount != 4 {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
}

func TestBrowserMetadataFromHeadersRejectsUnknownAndMalformedInput(t *testing.T) {
	unknown := httptest.NewRequest("POST", "/dns-query", nil)
	unknown.Header.Set(browserClassificationHeader, "unknown")
	if browserMetadataFromHeaders(unknown) != nil {
		t.Fatal("unknown DNS must never create browsing metadata")
	}

	malformed := httptest.NewRequest("POST", "/dns-query", nil)
	malformed.Header.Set(browserClassificationHeader, "browsing")
	malformed.Header.Set(browserConfidenceHeader, "99")
	malformed.Header.Set(browserForegroundPackageHeader, "not a package")
	malformed.Header.Set(browserRootDomainHeader, "reddit.com")
	malformed.Header.Set(browserSiteHeader, "reddit.com")
	malformed.Header.Set(browserForegroundObservedAtHeader, "1")
	malformed.Header.Set(browserClusterStartedAtHeader, "1")
	malformed.Header.Set(browserClusterQueryCountHeader, "2")
	if browserMetadataFromHeaders(malformed) != nil {
		t.Fatal("malformed foreground package must be rejected")
	}
}
