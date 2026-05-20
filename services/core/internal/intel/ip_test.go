package intel

import (
	"reflect"
	"testing"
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
