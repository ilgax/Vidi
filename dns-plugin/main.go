// MiHRu DNS proxy — standalone DoH server for device monitoring.
//
// Each enrolled iOS device sends DoH queries to this service with an
// X-Device-ID header (set in the .mobileconfig DNSSettings payload via
// HTTPExtraHeaders). The proxy:
//
//  1. Deduplicates queries: same device+domain within 5 minutes is logged once.
//  2. Checks active block rules: returns NXDOMAIN for blocked domains.
//  3. Returns NXDOMAIN for use-application-dns.net (disables Firefox DoH).
//  4. Forwards the query to 1.1.1.1 DoH and returns the response.
//  5. Logs the query to the backend async (device never waits for the log write).
//
// Block rules are fetched from the backend every minute and held in memory.
//
// Environment variables:
//
//	LISTEN_ADDR   (default :8053)         — address to bind
//	BACKEND_URL   (default http://backend:8000)
//	DNS_UPSTREAM  (default https://1.1.1.1/dns-query)
//	DNS_API_KEY                           — shared secret, must match backend
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// ── Config ────────────────────────────────────────────────────────────────────

var (
	listenAddr = envOr("LISTEN_ADDR", ":8053")
	backendURL = envOr("BACKEND_URL", "http://backend:8000")
	upstream   = envOr("DNS_UPSTREAM", "https://1.1.1.1/dns-query")
	apiKey     = envOr("DNS_API_KEY", "")
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// ── Shared HTTP client ────────────────────────────────────────────────────────

var httpClient = &http.Client{Timeout: 5 * time.Second}

// ── Deduplication cache ───────────────────────────────────────────────────────
//
// Keeps a "device:domain" → expiry map in memory.
// A query is considered a duplicate if the same device queried the same
// root domain within the last 5 minutes. Pruned lazily on each access.

const dedupTTL = 5 * time.Minute

var (
	dedupMu sync.Mutex
	dedup   = make(map[string]time.Time)
)

// seen returns true if (deviceID, domain) was already seen within dedupTTL.
// If not seen, it records the observation and returns false.
func seen(deviceID, domain string) bool {
	key := deviceID + ":" + domain
	now := time.Now()

	dedupMu.Lock()
	defer dedupMu.Unlock()

	for k, exp := range dedup {
		if now.After(exp) {
			delete(dedup, k)
		}
	}

	if exp, ok := dedup[key]; ok && now.Before(exp) {
		return true
	}
	dedup[key] = now.Add(dedupTTL)
	return false
}

// ── Block rules cache ─────────────────────────────────────────────────────────
//
// Fetched from GET /api/dns/blocks every minute.
// Global rules (device_id == nil) apply to every device.
// Per-device rules apply to a specific device UUID.

type blockEntry struct {
	Domain   string  `json:"domain"`
	DeviceID *string `json:"device_id"`
}

var (
	blockMu      sync.RWMutex
	globalBlocks = make(map[string]struct{})            // domain → applies everywhere
	deviceBlocks = make(map[string]map[string]struct{}) // device_id → domain set
)

func refreshBlocks() bool {
	req, err := http.NewRequest(http.MethodGet, backendURL+"/api/dns/blocks", nil)
	if err != nil {
		slog.Error("blocks: build request", "err", err)
		return false
	}
	req.Header.Set("X-DNS-Key", apiKey)

	resp, err := httpClient.Do(req)
	if err != nil {
		slog.Error("blocks: fetch failed", "err", err)
		return false
	}
	defer resp.Body.Close()

	var result struct {
		Data []blockEntry `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		slog.Error("blocks: decode failed", "err", err)
		return false
	}

	gb := make(map[string]struct{})
	db := make(map[string]map[string]struct{})
	for _, e := range result.Data {
		if e.DeviceID == nil {
			gb[e.Domain] = struct{}{}
		} else {
			if db[*e.DeviceID] == nil {
				db[*e.DeviceID] = make(map[string]struct{})
			}
			db[*e.DeviceID][e.Domain] = struct{}{}
		}
	}

	blockMu.Lock()
	globalBlocks = gb
	deviceBlocks = db
	blockMu.Unlock()

	slog.Info("blocks refreshed", "count", len(result.Data))
	return true
}

func isBlocked(deviceID, domain string) bool {
	blockMu.RLock()
	defer blockMu.RUnlock()
	if _, ok := globalBlocks[domain]; ok {
		return true
	}
	if rules, ok := deviceBlocks[deviceID]; ok {
		if _, ok := rules[domain]; ok {
			return true
		}
	}
	return false
}

// ── Root domain extraction ────────────────────────────────────────────────────
//
// Strips subdomains to the registrable domain using a simple last-two-labels
// heuristic. Accurate for the vast majority of consumer domains (instagram.com,
// tiktok.com, etc.). Does not handle multi-part TLDs like .co.uk correctly —
// use golang.org/x/net/publicsuffix if that matters.

func rootDomain(name string) string {
	name = strings.TrimSuffix(name, ".")
	parts := strings.Split(name, ".")
	if len(parts) <= 2 {
		return name
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

// ── Upstream forwarding ───────────────────────────────────────────────────────

func forwardUpstream(msg *dns.Msg) (*dns.Msg, error) {
	packed, err := msg.Pack()
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodPost, upstream, bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	reply := new(dns.Msg)
	return reply, reply.Unpack(body)
}

// ── Backend logging ───────────────────────────────────────────────────────────

type logPayload struct {
	DeviceID string `json:"device_id"`
	Domain   string `json:"domain"`
	Blocked  bool   `json:"blocked"`
}

func logQuery(deviceID, domain string, blocked bool) {
	body, _ := json.Marshal(logPayload{DeviceID: deviceID, Domain: domain, Blocked: blocked})

	req, err := http.NewRequest(http.MethodPost, backendURL+"/api/dns/log", bytes.NewReader(body))
	if err != nil {
		slog.Error("log: build request", "err", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-DNS-Key", apiKey)

	resp, err := httpClient.Do(req)
	if err != nil {
		slog.Error("log: request failed", "err", err)
		return
	}
	resp.Body.Close()
}

// ── DoH handler ───────────────────────────────────────────────────────────────

func nxdomain(query *dns.Msg) []byte {
	reply := new(dns.Msg)
	reply.SetReply(query)
	reply.Rcode = dns.RcodeNameError
	packed, _ := reply.Pack()
	return packed
}

func handleDoH(w http.ResponseWriter, r *http.Request) {
	deviceID := r.Header.Get("X-Device-ID")
	if deviceID == "" {
		http.Error(w, "missing X-Device-ID", http.StatusBadRequest)
		return
	}

	// RFC 8484: DoH uses POST with application/dns-message body.
	// iOS always uses POST; GET support is omitted intentionally.
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil || len(body) == 0 {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}

	msg := new(dns.Msg)
	if err := msg.Unpack(body); err != nil {
		http.Error(w, "invalid dns message", http.StatusBadRequest)
		return
	}
	if len(msg.Question) == 0 {
		http.Error(w, "no question", http.StatusBadRequest)
		return
	}

	domain := rootDomain(msg.Question[0].Name)

	// Canary domain: returning NXDOMAIN here causes Firefox to automatically
	// disable its internal DoH resolver (use-application-dns.net is Firefox's
	// canary check — NXDOMAIN = "network policy disables DoH").
	if domain == "use-application-dns.net" {
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(nxdomain(msg))
		return
	}

	blocked := isBlocked(deviceID, domain)

	if blocked {
		if !seen(deviceID, domain) {
			go logQuery(deviceID, domain, true)
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(nxdomain(msg))
		return
	}

	reply, err := forwardUpstream(msg)
	if err != nil {
		slog.Error("upstream error", "domain", domain, "err", err)
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}

	if !seen(deviceID, domain) {
		go logQuery(deviceID, domain, false)
	}

	packed, err := reply.Pack()
	if err != nil {
		http.Error(w, "pack error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/dns-message")
	w.Write(packed)
}

// ── Main ──────────────────────────────────────────────────────────────────────

func main() {
	slog.Info("MiHRu DNS proxy starting", "addr", listenAddr)

	// Initial block rules load — retry up to 10 times with 3s backoff in case
	// the backend is still warming up despite the Docker healthcheck.
	go func() {
		for range 10 {
			if refreshBlocks() {
				break
			}
			time.Sleep(3 * time.Second)
		}
	}()
	go func() {
		for range time.NewTicker(time.Minute).C {
			_ = refreshBlocks()
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/dns-query", handleDoH)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	if err := http.ListenAndServe(listenAddr, mux); err != nil {
		slog.Error("server failed", "err", err)
		os.Exit(1)
	}
}
