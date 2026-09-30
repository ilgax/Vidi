package intel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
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
	ipApiUrl   = "https://api.ipapi.is"
)

const cacheTTL = 10 * time.Minute
const maxCacheSize = 10000

var cleanupInterval = 2 * time.Minute

func StartCleanup(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				cacheMu.Lock()
				if len(cache) > maxCacheSize {
					slog.Warn("ip cache oversized, clearing", "size", len(cache))
					for k := range cache {
						delete(cache, k)
					}
				} else {
					now := time.Now()
					for k, v := range cache {
						if now.After(v.expiry) {
							delete(cache, k)
						}
					}
				}
				cacheMu.Unlock()
			case <-ctx.Done():
				slog.Info("intel cleanup stopping")
				return
			}
		}
	}()
}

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

	query := url.Values{"q": {ip}}
	if ipApiKey != "" {
		query.Set("key", ipApiKey)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ipApiUrl+"/?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("ipapi.is request could not be built")
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		// *url.Error embeds the request URL, which carries the API key.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, fmt.Errorf("ipapi.is request failed: %w", urlErr.Err)
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ipapi.is returned status %d", resp.StatusCode)
	}

	var data map[string]interface{}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data); err != nil {
		return nil, err
	}

	info := parseResponse(ip, data)

	cacheMu.Lock()
	cache[ip] = cacheEntry{info: info, expiry: time.Now().Add(cacheTTL)}
	cacheMu.Unlock()

	slog.Info("ip intelligence lookup", "ip", ip, "country", info.Country, "asn", info.ASN, "type", info.IPType)
	return info, nil
}

func IsPrivate(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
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
