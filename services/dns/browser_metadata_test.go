package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestBrowserMetadataFromHeadersAcceptsOnlyHighConfidenceCompleteBrowsing(t *testing.T) {
	req := httptest.NewRequest("POST", "/dns-query", nil)
	req.Header.Set(browserClassificationHeader, "browsing")
	req.Header.Set(browserConfidenceHeader, "94")
	req.Header.Set(browserForegroundPackageHeader, "com.android.chrome")
	now := time.UnixMilli(1_720_000_000_200).UTC()
	req.Header.Set(browserForegroundObservedAtHeader, "1720000000100")
	req.Header.Set(browserRootDomainHeader, "reddit.com")
	req.Header.Set(browserSiteHeader, "reddit.com")
	req.Header.Set(browserClusterStartedAtHeader, "1720000000000")
	req.Header.Set(browserClusterQueryCountHeader, "4")

	metadata := browserMetadataFromHeadersAt(req, now)
	if metadata == nil {
		t.Fatal("expected confirmed browsing metadata")
	}
	if metadata.Site != "reddit.com" || metadata.ForegroundPackage != "com.android.chrome" || metadata.DNSQueryCount != 4 {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
}

func TestBrowserMetadataTimestampValidationRejectsFutureAndUnrelatedValues(t *testing.T) {
	now := time.UnixMilli(1_720_000_000_000).UTC()
	makeRequest := func(foregroundAt, clusterAt int64) *http.Request {
		req := httptest.NewRequest("POST", "/dns-query", nil)
		req.Header.Set(browserClassificationHeader, "browsing")
		req.Header.Set(browserConfidenceHeader, "94")
		req.Header.Set(browserForegroundPackageHeader, "com.android.chrome")
		req.Header.Set(browserForegroundObservedAtHeader, strconv.FormatInt(foregroundAt, 10))
		req.Header.Set(browserRootDomainHeader, "reddit.com")
		req.Header.Set(browserSiteHeader, "reddit.com")
		req.Header.Set(browserClusterStartedAtHeader, strconv.FormatInt(clusterAt, 10))
		req.Header.Set(browserClusterQueryCountHeader, "4")
		return req
	}
	if browserMetadataFromHeadersAt(makeRequest(now.Add(11*time.Minute).UnixMilli(), now.UnixMilli()), now) != nil {
		t.Fatal("far-future foreground timestamp accepted")
	}
	if browserMetadataFromHeadersAt(makeRequest(now.UnixMilli(), now.Add(11*time.Minute).UnixMilli()), now) != nil {
		t.Fatal("far-future cluster timestamp accepted")
	}
	if browserMetadataFromHeadersAt(makeRequest(now.Add(-time.Minute).UnixMilli(), now.UnixMilli()), now) != nil {
		t.Fatal("unrelated foreground and cluster timestamps accepted")
	}
}

func TestConfirmedBrowsingDeliveryIsIndependentFromRawDnsDedup(t *testing.T) {
	metadata := &browsingLogMetadata{Classification: "browsing"}
	if shouldDeliverBrowsingOnly(false, metadata) {
		t.Fatal("new raw DNS log should carry browsing metadata with its raw delivery")
	}
	if !shouldDeliverBrowsingOnly(true, metadata) {
		t.Fatal("new browsing cluster inside raw DNS dedup TTL must still be delivered")
	}
	if shouldDeliverBrowsingOnly(true, nil) {
		t.Fatal("raw DNS dedup must not create browsing delivery without confirmed metadata")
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
