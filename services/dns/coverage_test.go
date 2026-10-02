package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
)

func TestInitDB_NoURL(t *testing.T) {
	old := dbUrl
	dbUrl = ""
	defer func() { dbUrl = old }()

	err := initDB()
	if err == nil {
		t.Error("expected error when DATABASE_URL is not set")
	}
}

func TestInitDB_InvalidDSN(t *testing.T) {
	old := dbUrl
	dbUrl = "not-a-valid-dsn"
	defer func() { dbUrl = old }()

	err := initDB()
	if err == nil {
		t.Error("expected error for invalid DSN")
	}
}

func TestStartDedupCleaner(t *testing.T) {
	resetDedup()
	seen("dev1", "test.com")
	stop := make(chan struct{})
	go startDedupCleaner(stop)
	time.Sleep(100 * time.Millisecond)
	close(stop)
	time.Sleep(50 * time.Millisecond)
	// Just verify it doesn't panic
}

func TestStartCacheCleaner(t *testing.T) {
	cacheMu.Lock()
	cache["test-key"] = cEntry{data: []byte("test"), created: time.Now().Add(-10 * time.Minute), ttl: 1 * time.Minute}
	cacheMu.Unlock()

	stop := make(chan struct{})
	go startCacheCleaner(stop)
	// The cleaner ticks every 60s, so just verify it starts and stops without panic.
	time.Sleep(50 * time.Millisecond)
	close(stop)
	time.Sleep(50 * time.Millisecond)
}

func TestMinTTL_NoAnswers(t *testing.T) {
	msg := newDNSMsg()
	ttl := minTTL(msg)
	if ttl != 0 {
		t.Errorf("expected 0 TTL for no answers, got %v", ttl)
	}
}

func TestLookupCache_Miss(t *testing.T) {
	cacheMu.Lock()
	cache = make(map[string]cEntry)
	cacheMu.Unlock()

	_, _, ok := lookupCache("nonexistent")
	if ok {
		t.Error("expected cache miss for nonexistent key")
	}
}

func TestLookupCache_Hit(t *testing.T) {
	cacheMu.Lock()
	cache["hit-key"] = cEntry{data: []byte("cached"), created: time.Now(), ttl: 5 * time.Minute}
	cacheMu.Unlock()

	data, _, ok := lookupCache("hit-key")
	if !ok {
		t.Fatal("expected cache hit")
	}
	if string(data) != "cached" {
		t.Errorf("expected 'cached', got %s", string(data))
	}
}

func TestLookupCache_Expired(t *testing.T) {
	cacheMu.Lock()
	cache["expired-key"] = cEntry{data: []byte("old"), created: time.Now().Add(-10 * time.Minute), ttl: 1 * time.Minute}
	cacheMu.Unlock()

	_, _, ok := lookupCache("expired-key")
	if ok {
		t.Error("expected cache miss for expired entry")
	}
}

func TestStoreCache_ZeroTTL(t *testing.T) {
	cacheMu.Lock()
	cache = make(map[string]cEntry)
	cacheMu.Unlock()

	storeCache("zero-ttl", []byte("data"), 0)

	cacheMu.Lock()
	_, exists := cache["zero-ttl"]
	cacheMu.Unlock()
	if exists {
		t.Error("should not store cache entry with 0 TTL")
	}
}

func TestStoreCache_CappedTTL(t *testing.T) {
	cacheMu.Lock()
	cache = make(map[string]cEntry)
	cacheMu.Unlock()

	storeCache("capped", []byte("data"), 10*time.Minute)

	cacheMu.Lock()
	entry := cache["capped"]
	cacheMu.Unlock()
	if entry.ttl > maxCacheTTL {
		t.Errorf("TTL should be capped at %v, got %v", maxCacheTTL, entry.ttl)
	}
}

func TestStoreCache_OwnsData(t *testing.T) {
	cacheMu.Lock()
	cache = make(map[string]cEntry)
	cacheMu.Unlock()

	// handleDoH packs the upstream reply after caching it, and Pack reuses
	// the message buffer in place.
	reply := []byte("upstream-reply")
	storeCache("owned", reply, time.Minute)
	copy(reply, "repacked-bytes")

	data, _, ok := lookupCache("owned")
	if !ok || string(data) != "upstream-reply" {
		t.Fatalf("cached response changed with the caller's buffer: %q", data)
	}
}

func TestQueueLog_NotShuttingDown(t *testing.T) {
	isShuttingDown.Store(false)
	// queueLog sends to logChan which has capacity 1000
	// Just verify it doesn't block
	queueLog("dev1", "test.com", "1.2.3.4", false)
}

func TestQueueLog_ShuttingDown(t *testing.T) {
	isShuttingDown.Store(true)
	defer isShuttingDown.Store(false)
	queueLog("dev1", "test.com", "1.2.3.4", false)
	// Should drop silently
}

func TestGetClientIP_NoXFF(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "192.168.1.1:12345"
	ip := getClientIP(req)
	if ip != "192.168.1.1" {
		t.Errorf("expected 192.168.1.1, got %s", ip)
	}
}

func TestGetClientIP_WithXFF(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.0.1")
	ip := getClientIP(req)
	if ip != "203.0.113.5" {
		t.Errorf("expected 203.0.113.5, got %s", ip)
	}
}

func TestGetClientIP_IPv6(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", nil)
	req.RemoteAddr = "[::1]:12345"
	ip := getClientIP(req)
	// Should return ::1 (without port)
	if ip == "[::1]:12345" {
		t.Error("should strip port from IPv6 address")
	}
}

func TestNxdomain(t *testing.T) {
	msg := newDNSMsg()
	setQuestion(msg, "example.com")
	replyData := nxdomain(msg)
	reply := new(dns.Msg)
	reply.Data = replyData
	if err := reply.Unpack(); err != nil {
		t.Fatalf("unpack failed: %v", err)
	}
	if reply.Rcode != 3 { // NXDOMAIN
		t.Errorf("expected rcode 3 (NXDOMAIN), got %d", reply.Rcode)
	}
}

func newDNSMsg() *dns.Msg {
	msg := new(dns.Msg)
	return msg
}

func setQuestion(msg *dns.Msg, domain string) {
	dnsutil.SetQuestion(msg, dnsutil.Fqdn(domain), dns.TypeA)
}
