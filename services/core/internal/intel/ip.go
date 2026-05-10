package intel

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type IPInfo struct {
	IP           string `json:"ip"`
	Country      string `json:"country"` // ISO 3166-1 alpha-2, e.g. "TR"
	ASN          string `json:"asn"`     // e.g. "AS12345"
	IPType       string `json:"ip_type"` // 'residential' | 'datacenter' | 'vpn' | 'tor' | 'unknown'
	IsVPN        bool   `json:"is_vpn"`
	IsTor        bool   `json:"is_tor"`
	IsDatacenter bool   `json:"is_datacenter"`
}

type cacheEntry struct {
	info   *IPInfo
	expiry time.Time
}

var (
	cache      = make(map[string]cacheEntry)
	cacheMu    sync.RWMutex
	httpClient = &http.Client{Timeout: 5 * time.Second}
	ipApiKey   = os.Getenv("IPAPI_KEY")
)

const cacheTTL = 10 * time.Minute

func Lookup(ctx context.Context, ip string) (*IPInfo, error) {
	if IsPrivate(ip) {
		return nil, nil
	}

	cacheMu.RLock()
	entry, ok := cache[ip]
	cacheMu.RUnlock()

	if ok && time.Now().Before(entry.expiry) {
		slog.Debug("ip intelligence cache hit", "ip", ip)
		return entry.info, nil
	}

	url := fmt.Sprintf("https://api.ipapi.is/?q=%s", ip)
	if ipApiKey != "" {
		url += "&key=" + ipApiKey
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ipapi.is returned status %d", resp.StatusCode)
	}

	var data map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	info := parseResponse(ip, data)

	cacheMu.Lock()
	cache[ip] = cacheEntry{info: info, expiry: time.Now().Add(cacheTTL)}
	cacheMu.Unlock()

	slog.Info("ip intelligence lookup", "ip", ip, "country", info.Country, "asn", info.ASN, "type", info.IPType)
	return info, nil
}

func IsPrivate(ip string) bool {
	return ip == "127.0.0.1" || ip == "::1" ||
		strings.HasPrefix(ip, "192.168.") ||
		strings.HasPrefix(ip, "10.") ||
		strings.HasPrefix(ip, "172.16.") || // Rough check for 172.16.0.0/12
		strings.HasPrefix(ip, "172.17.") ||
		strings.HasPrefix(ip, "172.18.") ||
		strings.HasPrefix(ip, "172.19.") ||
		strings.HasPrefix(ip, "172.2") ||
		strings.HasPrefix(ip, "172.3")
}

func parseResponse(ip string, data map[string]interface{}) *IPInfo {
	info := &IPInfo{IP: ip}

	if asnObj, ok := data["asn"].(map[string]interface{}); ok {
		if asn, ok := asnObj["asn"]; ok {
			info.ASN = fmt.Sprintf("%v", asn)
		}
	}

	if locObj, ok := data["location"].(map[string]interface{}); ok {
		if country, ok := locObj["country_code"].(string); ok {
			info.Country = country
		}
	}

	info.IsVPN = getBool(data, "is_vpn")
	info.IsTor = getBool(data, "is_tor")
	info.IsDatacenter = getBool(data, "is_datacenter")

	// Classify
	if info.IsTor {
		info.IPType = "tor"
	} else if info.IsVPN {
		info.IPType = "vpn"
	} else if info.IsDatacenter {
		info.IPType = "datacenter"
	} else if info.ASN != "" {
		info.IPType = "residential"
	} else {
		info.IPType = "unknown"
	}

	return info
}

func getBool(data map[string]interface{}, key string) bool {
	if v, ok := data[key].(bool); ok {
		return v
	}
	return false
}
