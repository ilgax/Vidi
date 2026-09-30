package intel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestIsPrivate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		ip       string
		expected bool
	}{
		{"127.0.0.1", true},
		{"::1", true},
		{"192.168.1.5", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"8.8.8.8", false},
		{"1.1.1.1", false},
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			t.Parallel()
			if got := IsPrivate(tt.ip); got != tt.expected {
				t.Errorf("IsPrivate(%q) = %v, want %v", tt.ip, got, tt.expected)
			}
		})
	}
}

func TestParseResponse(t *testing.T) {
	t.Parallel()

	ip := "1.2.3.4"
	data := map[string]interface{}{
		"asn": map[string]interface{}{
			"asn": 12345,
		},
		"location": map[string]interface{}{
			"country_code": "US",
		},
		"is_vpn":        true,
		"is_datacenter": false,
		"is_tor":        false,
	}

	expected := &IPInfo{
		IP:           ip,
		Country:      "US",
		ASN:          "12345",
		IPType:       "vpn",
		IsVPN:        true,
		IsDatacenter: false,
		IsTor:        false,
	}

	got := parseResponse(ip, data)
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("parseResponse() = %+v, want %+v", got, expected)
	}
}

func TestLookup(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "8.8.8.8" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"asn":{"asn":15169},"location":{"country_code":"US"},"is_datacenter":true}`))
			return
		}
		if r.URL.Query().Get("q") == "8.8.4.4" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{bad json`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	oldURL := ipApiUrl
	ipApiUrl = ts.URL
	defer func() { ipApiUrl = oldURL }()

	// Test Private IP
	info, err := Lookup(context.Background(), "192.168.1.1")
	if err != nil || info != nil {
		t.Errorf("Expected nil for private IP, got %v, %v", info, err)
	}

	// Test 8.8.8.8
	info, err = Lookup(context.Background(), "8.8.8.8")
	if err != nil || info == nil || info.Country != "US" {
		t.Errorf("Expected US for 8.8.8.8, got %v, %v", info, err)
	}

	// Test cache hit
	info2, err := Lookup(context.Background(), "8.8.8.8")
	if err != nil || info2 == nil || info2.Country != "US" {
		t.Errorf("Expected cache hit to succeed, got %v, %v", info2, err)
	}

	// Test Server Error
	_, err = Lookup(context.Background(), "1.1.1.1")
	if err == nil {
		t.Errorf("Expected error for 1.1.1.1")
	}

	// Test Bad JSON
	_, err = Lookup(context.Background(), "8.8.4.4")
	if err == nil {
		t.Errorf("Expected error for 8.8.4.4")
	}
}

func TestStartCleanup(t *testing.T) {
	oldInterval := cleanupInterval
	cleanupInterval = 10 * time.Millisecond
	defer func() { cleanupInterval = oldInterval }()

	ctx, cancel := context.WithCancel(context.Background())

	cacheMu.Lock()
	// Add expired item
	cache["1.2.3.4"] = cacheEntry{info: &IPInfo{}, expiry: time.Now().Add(-1 * time.Hour)}

	// Add too many items to trigger maxCacheSize condition
	for i := 0; i < maxCacheSize+1; i++ {
		cache[fmt.Sprintf("10.0.0.%d", i)] = cacheEntry{expiry: time.Now().Add(1 * time.Hour)}
	}
	cacheMu.Unlock()

	StartCleanup(ctx)
	time.Sleep(50 * time.Millisecond)
	cancel()

	cacheMu.RLock()
	size := len(cache)
	cacheMu.RUnlock()

	if size > 0 {
		t.Errorf("expected cache to be cleared due to maxCacheSize, got size %d", size)
	}
}

func TestLookupTransportErrorDoesNotLeakAPIKey(t *testing.T) {
	oldURL, oldKey := ipApiUrl, ipApiKey
	ipApiUrl, ipApiKey = "http://127.0.0.1:1", "secret-api-key"
	defer func() { ipApiUrl, ipApiKey = oldURL, oldKey }()

	_, err := Lookup(context.Background(), "9.9.9.9")
	if err == nil || strings.Contains(err.Error(), "secret-api-key") {
		t.Fatalf("transport error leaked the API key: %v", err)
	}
}
