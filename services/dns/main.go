// Vidi DNS proxy — standalone DoH server for device monitoring.
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/net/publicsuffix"
)

// ── Config ────────────────────────────────────────────────────────────────────

var (
	listenAddr = envOr("LISTEN_ADDR", ":8053")
	backendURL = envOr("BACKEND_URL", "http://backend:8000")
	upstream   = envOr("DNS_UPSTREAM", "https://1.1.1.1/dns-query")
	apiKey     = envOr("DNS_API_KEY", "")
	dbUrl      = envOr("DATABASE_URL", "")
)

const dnsProxyAuthHeader = "X-Vidi-Proxy-Auth"

// dohLimiter throttles DNS queries per signed device ID so a single
// compromised token cannot saturate the upstream resolver. Rate/​burst
// are deliberately generous for normal device traffic but cap abuse.
var dohLimiter = newTokenBucketLimiter(
	envFloat("DNS_RATE_LIMIT_RATE", 10),  // 10 token refill per second
	envFloat("DNS_RATE_LIMIT_BURST", 60), // allow a short burst of 60
)

// Invalid X-Device-ID values are keyed only by the normalized source address
// until their signature has been verified. This prevents attacker-controlled
// credentials from becoming persistent limiter identities.
var dohPreAuthLimiter = newTokenBucketLimiter(
	envFloat("DNS_PREAUTH_RATE_LIMIT_RATE", 2),
	envFloat("DNS_PREAUTH_RATE_LIMIT_BURST", 20),
)

// Typed DoH authentication classifications. handleDoH maps these via
// errors.Is so HTTP status never depends on string matching:
//
//	errAuthMissingDeviceID -> 400
//	errAuthRateLimit       -> 429
//	errAuthBackend         -> 503 (authorization DB unavailable)
//	everything else        -> 401 (invalid token, mTLS failure, unknown or
//	                               removed device)
var (
	errAuthMissingDeviceID = errors.New("missing X-Device-ID")
	errAuthInvalidToken    = errors.New("invalid or unauthorized device token")
	errAuthRateLimit       = errors.New("rate limit exceeded")
	errAuthDeviceRejected  = errors.New("device is no longer authorized")
	errAuthCertificate     = errors.New("client certificate authentication failed")
	errAuthBackend         = errors.New("device authorization unavailable")
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

var (
	httpClient = &http.Client{Timeout: 3 * time.Second}
	dbPool     *pgxpool.Pool

	wsConn  *websocket.Conn
	wsMu    sync.Mutex
	writeMu sync.Mutex

	pendingLogAcks sync.Map
)

func databasePoolConfig(databaseURL string) (*pgxpool.Config, error) {
	if databaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL not set")
	}

	dsn := databaseURL
	if strings.HasPrefix(dsn, "postgresql+") {
		idx := strings.Index(dsn, ":")
		if idx != -1 {
			dsn = "postgres" + dsn[idx:]
		}
	}

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid DSN: %w", err)
	}

	config.MaxConns = 5
	if raw, exists := os.LookupEnv("DNS_DB_MAX_CONNS"); exists {
		value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 32)
		if err != nil || value < 1 {
			return nil, fmt.Errorf("DNS_DB_MAX_CONNS must be a positive integer")
		}
		config.MaxConns = int32(value)
	}
	config.MinConns = 1
	config.MinIdleConns = 0
	config.MaxConnLifetime = 30 * time.Minute
	config.MaxConnLifetimeJitter = 2 * time.Minute
	config.MaxConnIdleTime = time.Minute
	config.HealthCheckPeriod = 30 * time.Second
	config.ConnConfig.RuntimeParams["application_name"] = "vidi-dns"
	return config, nil
}

func initDB() error {
	config, err := databasePoolConfig(dbUrl)
	if err != nil {
		return err
	}

	var pool *pgxpool.Pool
	maxRetries := 10
	for i := 0; i < maxRetries; i++ {
		pool, err = pgxpool.NewWithConfig(context.Background(), config)
		if err == nil {
			if err = pool.Ping(context.Background()); err == nil {
				slog.Info("dns-proxy database connected successfully", "max_connections", config.MaxConns)
				dbPool = pool
				return nil
			}
			pool.Close()
		}

		slog.Warn("database not ready, retrying...", "attempt", i+1, "err", err)
		time.Sleep(3 * time.Second)
	}

	return fmt.Errorf("failed to connect to database: %w", err)
}

func initializePolicy(initDatabase func() error, loadInitialBlocks func() bool) error {
	if err := initDatabase(); err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}
	if !loadInitialBlocks() {
		return errors.New("load initial block policy")
	}
	return nil
}

// ── Deduplication cache ───────────────────────────────────────────────────────

const dedupTTL = 5 * time.Minute
const deviceAuthTTL = 30 * time.Second

var (
	dedupMu sync.Mutex
	dedup   = make(map[string]time.Time)

	deviceAuthMu    sync.Mutex
	deviceAuthCache = make(map[string]deviceAuthEntry)
)

type deviceAuthEntry struct {
	authorized bool
	expiresAt  time.Time
}

// deviceAuthSQL is the sole authorization criterion for DoH clients: the
// device must exist and must not be explicitly removed. offline, silent, and
// vpn_suspected devices remain authorized — only explicit removal revokes
// DNS access.
const deviceAuthSQL = "SELECT dns_credential_hash FROM devices WHERE id = $1 AND removed_at IS NULL"

// deviceAuthLookup is an indirection seam so unit tests can exercise the
// authorization policy without a live PostgreSQL pool. Production always
// uses dbPool.
var deviceAuthLookup = func(ctx context.Context, deviceID string) (bool, error) {
	_, active, err := lookupDeviceAuthorization(ctx, deviceID)
	return active, err
}

func deviceAuthorized(ctx context.Context, deviceID string) (bool, error) {
	// Unit tests exercise the handler without initializing PostgreSQL.
	// Production refuses to start when the pool cannot be initialized.
	if dbPool == nil {
		return true, nil
	}
	return deviceAuthorizedVia(ctx, deviceID, deviceAuthLookup)
}

// deviceAuthorizedVia is the authorization policy with the lookup injected;
// used by production (deviceAuthLookup) and by unit tests.
//
// Result contract:
//   - (true, nil)  -> AUTHORIZED (device exists, removed_at IS NULL)
//   - (false, nil) -> UNAUTHORIZED (device missing or removed)
//   - (false, err) -> BACKEND ERROR (authorization DB query failed)
//
// Backend errors are NOT cached and NOT encoded as unauthorized, so a
// PostgreSQL outage surfaces as an infrastructure failure (503) instead of
// a permanent authorization rejection that the client could confuse with
// revocation.
func deviceAuthorizedVia(ctx context.Context, deviceID string, lookup func(context.Context, string) (bool, error)) (bool, error) {
	now := time.Now()
	deviceAuthMu.Lock()
	if cached, ok := deviceAuthCache[deviceID]; ok && now.Before(cached.expiresAt) {
		deviceAuthMu.Unlock()
		return cached.authorized, nil
	}
	deviceAuthMu.Unlock()

	authorized, err := lookup(ctx, deviceID)
	if err != nil {
		slog.Error("device authorization lookup failed", "device_id", deviceID, "err", err)
		// Do not cache a failed lookup as unauthorized: a later successful
		// lookup must be able to recover normally.
		return false, err
	}

	deviceAuthMu.Lock()
	deviceAuthCache[deviceID] = deviceAuthEntry{
		authorized: authorized,
		expiresAt:  now.Add(deviceAuthTTL),
	}
	deviceAuthMu.Unlock()
	return authorized, nil
}

func seen(deviceID, domain string) bool {
	key := deviceID + ":" + domain
	now := time.Now()

	dedupMu.Lock()
	defer dedupMu.Unlock()

	// Hot path: point lookup only. Expiry sweeps are handled by the
	// background startDedupCleaner goroutine to avoid O(N) work per request.
	if exp, ok := dedup[key]; ok && now.Before(exp) {
		return true
	}
	dedup[key] = now.Add(dedupTTL)
	return false
}

// startDedupCleaner runs a background goroutine that periodically removes
// expired entries from the deduplication map, keeping the O(N) sweep off
// the hot DNS-query path.
func startDedupCleaner(stop <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				now := time.Now()
				dedupMu.Lock()
				for k, exp := range dedup {
					if now.After(exp) {
						delete(dedup, k)
					}
				}
				dedupMu.Unlock()
			case <-stop:
				return
			}
		}
	}()
}

// ── DNS response cache ─────────────────────────────────────────────────────────

const maxCacheTTL = 5 * time.Minute

type cEntry struct {
	data    []byte
	created time.Time
	ttl     time.Duration
}

var (
	cacheMu sync.Mutex
	cache   = make(map[string]cEntry)

	metricsMu   sync.Mutex
	cacheHits   int64
	cacheMisses int64
	cacheStores int64
)

func lookupCache(key string) ([]byte, time.Duration, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()

	e, ok := cache[key]
	if !ok {
		metricsMu.Lock()
		cacheMisses++
		metricsMu.Unlock()
		return nil, 0, false
	}
	if time.Since(e.created) > e.ttl {
		delete(cache, key)
		metricsMu.Lock()
		cacheMisses++
		metricsMu.Unlock()
		return nil, 0, false
	}
	metricsMu.Lock()
	cacheHits++
	metricsMu.Unlock()
	return e.data, time.Since(e.created), true
}

func prepareCachedResponse(data []byte, age time.Duration, queryID uint16) ([]byte, error) {
	msg := new(dns.Msg)
	msg.Data = append([]byte(nil), data...)
	if err := msg.Unpack(); err != nil {
		return nil, err
	}

	msg.ID = queryID
	ageSeconds := uint32(age / time.Second)
	// OPT is represented by msg.Pseudo in this DNS implementation. Age only
	// real resource-record sections so EDNS flags and extended RCODE metadata
	// are never treated as a TTL.
	for _, section := range [][]dns.RR{msg.Answer, msg.Ns, msg.Extra} {
		for _, rr := range section {
			header := rr.Header()
			if header == nil {
				continue
			}
			if header.TTL > ageSeconds {
				header.TTL -= ageSeconds
			} else {
				header.TTL = 0
			}
		}
	}
	if err := msg.Pack(); err != nil {
		return nil, err
	}
	return append([]byte(nil), msg.Data...), nil
}

func responseCacheKey(msg *dns.Msg) string {
	query := msg.Copy()
	query.ID = 0
	if err := query.Pack(); err != nil {
		return ""
	}
	sum := sha256.Sum256(query.Data)
	return hex.EncodeToString(sum[:])
}

func storeCache(key string, data []byte, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	if ttl > maxCacheTTL {
		ttl = maxCacheTTL
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()

	// Hot path: point insert only. Expiry sweeps are handled by the
	// background startCacheCleaner goroutine to avoid O(N) work per request.
	cache[key] = cEntry{data: data, created: time.Now(), ttl: ttl}
	metricsMu.Lock()
	cacheStores++
	metricsMu.Unlock()
}

// startCacheCleaner runs a background goroutine that periodically removes
// expired DNS cache entries, keeping the O(N) sweep off the hot DNS path.
func startCacheCleaner(stop <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				now := time.Now()
				cacheMu.Lock()
				for k, e := range cache {
					if now.After(e.created.Add(e.ttl)) {
						delete(cache, k)
					}
				}
				cacheMu.Unlock()
			case <-stop:
				return
			}
		}
	}()
}

func minTTL(msg *dns.Msg) time.Duration {
	minVal := uint32(0)
	for _, rr := range msg.Answer {
		if h := rr.Header(); h != nil && h.TTL > 0 && (minVal == 0 || h.TTL < minVal) {
			minVal = h.TTL
		}
	}
	if minVal == 0 {
		return 0
	}
	return time.Duration(minVal) * time.Second
}

// ── Block rules cache ─────────────────────────────────────────────────────────

var (
	blockMu      sync.RWMutex
	globalBlocks = make(map[string]struct{})
	deviceBlocks = make(map[string]map[string]struct{})
)

const blockRefreshPolicyQuery = `SELECT br.domain, d.id::text AS device_id
	 FROM block_rules br
	 JOIN devices d ON d.student_id = br.student_id
	 WHERE br.active = true AND br.action = 'block' AND br.student_id IS NOT NULL
	 UNION
	 SELECT br.domain, d.id::text AS device_id
	 FROM block_rules br
	 JOIN users u ON u.created_by = br.created_by AND u.role = 'student'
	 JOIN devices d ON d.student_id = u.id
	 WHERE br.active = true AND br.action = 'block' AND br.student_id IS NULL`

func refreshBlocks() bool {
	if dbPool == nil {
		slog.Error("blocks: no database pool")
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rows, err := dbPool.Query(ctx, blockRefreshPolicyQuery)
	if err != nil {
		slog.Error("blocks: query failed", "err", err)
		return false
	}
	defer rows.Close()
	return replaceBlockMaps(rows)
}

type blockRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func replaceBlockMaps(rows blockRows) bool {
	gb := make(map[string]struct{})
	db := make(map[string]map[string]struct{})
	for rows.Next() {
		var domain, deviceID string
		if err := rows.Scan(&domain, &deviceID); err != nil {
			slog.Error("blocks: row scan failed", "err", err)
			return false
		}
		domain = strings.ToLower(domain)
		if db[deviceID] == nil {
			db[deviceID] = make(map[string]struct{})
		}
		db[deviceID][domain] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		slog.Error("blocks: rows iteration error", "err", err)
		return false
	}

	blockMu.Lock()
	globalBlocks = gb
	deviceBlocks = db
	blockMu.Unlock()

	slog.Info("blocks refreshed", "device_rules", len(db))
	return true
}

func isBlocked(deviceID, domain string) bool {
	domain = strings.ToLower(domain)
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

func rootDomain(name string) string {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	registrable, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return name
	}
	return registrable
}

// ── Upstream forwarding ───────────────────────────────────────────────────────

func forwardUpstream(msg *dns.Msg) (*dns.Msg, error) {
	if err := msg.Pack(); err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodPost, upstream, bytes.NewReader(msg.Data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamDNSMessageSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxUpstreamDNSMessageSize {
		return nil, errors.New("upstream dns message too large")
	}

	reply := new(dns.Msg)
	reply.Data = body
	return reply, reply.Unpack()
}

// ── Backend logging ───────────────────────────────────────────────────────────

type logPayload struct {
	MessageID       string               `json:"message_id"`
	DeviceID        string               `json:"device_id"`
	Domain          string               `json:"domain"`
	QueriedAt       time.Time            `json:"queried_at"`
	Blocked         bool                 `json:"blocked"`
	IP              string               `json:"ip,omitempty"`
	BlockReason     string               `json:"block_reason,omitempty"`
	BlockCategories []string             `json:"block_categories,omitempty"`
	Browsing        *browsingLogMetadata `json:"browsing,omitempty"`
	// BrowsingOnly keeps high-confidence navigation delivery independent from
	// raw DNS's five-minute domain deduplication. Core persists only the
	// idempotent browsing cluster for these messages.
	BrowsingOnly bool `json:"browsing_only,omitempty"`
}

// browsingLogMetadata is derived by the Android client from a short-lived DNS
// burst plus a fresh browser foreground observation. It contains no URL,
// request content, usage-event timeline, or browser history.
type browsingLogMetadata struct {
	Classification           string `json:"classification"`
	Confidence               int    `json:"confidence"`
	ForegroundPackage        string `json:"foreground_package"`
	ForegroundObservedAtUnix int64  `json:"foreground_observed_at_unix_ms"`
	RootDomain               string `json:"root_domain"`
	Site                     string `json:"site"`
	ClusterStartedAtUnix     int64  `json:"cluster_started_at_unix_ms"`
	DNSQueryCount            int    `json:"dns_query_count"`
}

var (
	isShuttingDown atomic.Bool
	logChan        = make(chan logPayload, 1000)
	logSequence    atomic.Uint64
	logAckTimeout  = 10 * time.Second
	logRetryDelay  = 250 * time.Millisecond
)

func startLogWorker() {
	for i := 0; i < 10; i++ {
		go func() {
			for item := range logChan {
				sendSingleLog(item)
			}
		}()
	}
}

type dnsStreamAck struct {
	MessageID string `json:"message_id"`
	OK        bool   `json:"ok"`
	Retryable *bool  `json:"retryable,omitempty"`
}

type logDeliveryResult struct {
	ok        bool
	retryable bool
}

func newLogMessageID() string {
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), logSequence.Add(1))
}

func sendLogOnce(payload logPayload) logDeliveryResult {
	wsMu.Lock()
	conn := wsConn
	wsMu.Unlock()

	if conn == nil {
		return logDeliveryResult{retryable: true}
	}

	ackCh := make(chan logDeliveryResult, 1)
	pendingLogAcks.Store(payload.MessageID, ackCh)
	defer pendingLogAcks.Delete(payload.MessageID)

	writeMu.Lock()
	err := conn.WriteJSON(payload)
	writeMu.Unlock()
	if err != nil {
		slog.Error("dns stream: write failed", "event_type", "dns.delivery_failed", "device_id", payload.DeviceID, "message_id", payload.MessageID, "err", err)
		_ = conn.Close() // Force reconnect
		return logDeliveryResult{retryable: true}
	}

	select {
	case result := <-ackCh:
		return result
	case <-time.After(logAckTimeout):
		slog.Warn("dns stream: acknowledgement timeout", "event_type", "dns.acknowledgement_timeout", "device_id", payload.DeviceID, "message_id", payload.MessageID)
		_ = conn.Close()
		return logDeliveryResult{retryable: true}
	}
}

func deliverLog(payload logPayload) {
	deliverLogWithResultRetry(payload, sendLogOnce, logRetryDelay)
}

func deliverLogWithResultRetry(
	payload logPayload,
	attempt func(logPayload) logDeliveryResult,
	retryDelay time.Duration,
) {
	if payload.MessageID == "" {
		payload.MessageID = newLogMessageID()
	}
	for {
		result := attempt(payload)
		if result.ok {
			return
		}
		if !result.retryable {
			slog.Warn("log: permanently rejected, dropping", "event_type", "dns.permanent_rejection", "message_id", payload.MessageID, "device_id", payload.DeviceID)
			return
		}
		if isShuttingDown.Load() {
			return
		}
		slog.Warn("DNS delivery retry scheduled", "event_type", "dns.delivery_retry", "device_id", payload.DeviceID, "message_id", payload.MessageID)
		time.Sleep(retryDelay)
	}
}

func deliverLogWithRetry(payload logPayload, attempt func(logPayload) bool, retryDelay time.Duration) {
	deliverLogWithResultRetry(
		payload,
		func(item logPayload) logDeliveryResult {
			ok := attempt(item)
			return logDeliveryResult{ok: ok, retryable: !ok}
		},
		retryDelay,
	)
}

var logSender = newLogSender()

func newLogSender() *atomic.Value {
	sender := new(atomic.Value)
	sender.Store(deliverLog)
	return sender
}

func sendSingleLog(payload logPayload) {
	logSender.Load().(func(logPayload))(payload)
}

func readDnsStreamAcks(conn *websocket.Conn) error {
	for {
		var ack dnsStreamAck
		if err := conn.ReadJSON(&ack); err != nil {
			return err
		}
		if pending, ok := pendingLogAcks.LoadAndDelete(ack.MessageID); ok {
			retryable := true
			if ack.Retryable != nil {
				retryable = *ack.Retryable
			}
			pending.(chan logDeliveryResult) <- logDeliveryResult{
				ok:        ack.OK,
				retryable: retryable,
			}
		}
	}
}

func failPendingLogAcks() {
	pendingLogAcks.Range(func(key, value any) bool {
		if _, loaded := pendingLogAcks.LoadAndDelete(key); loaded {
			value.(chan logDeliveryResult) <- logDeliveryResult{retryable: true}
		}
		return true
	})
}

func startDnsLogStream() {
	go func() {
		backoff := 1 * time.Second
		maxBackoff := 60 * time.Second

		for {
			wsURL := strings.Replace(backendURL, "http://", "ws://", 1)
			wsURL = strings.Replace(wsURL, "https://", "wss://", 1)
			wsURL += "/internal/dns-stream"

			slog.Info("dns stream: connecting", "url", wsURL)

			conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
			if err != nil {
				slog.Error("dns stream: connect failed", "err", err, "backoff", backoff)
				time.Sleep(backoff)
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
				continue
			}

			// Send auth frame
			authReq := map[string]string{"api_key": apiKey}
			if err := conn.WriteJSON(authReq); err != nil {
				slog.Error("dns stream: auth failed", "err", err)
				_ = conn.Close()
				time.Sleep(backoff)
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
				continue
			}

			slog.Info("dns stream: connected")
			connectedAt := time.Now()

			wsMu.Lock()
			wsConn = conn
			wsMu.Unlock()

			// Dispatch persistence acknowledgements until the connection closes.
			if err := readDnsStreamAcks(conn); err != nil {
				slog.Error("dns stream: connection lost", "err", err)
			}
			failPendingLogAcks()

			wsMu.Lock()
			if wsConn == conn {
				wsConn = nil
			}
			wsMu.Unlock()
			_ = conn.Close()

			if time.Since(connectedAt) > 5*time.Second {
				backoff = 1 * time.Second
			}
			time.Sleep(backoff)
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}()
}

func queueLog(deviceID, domain, ip string, blocked bool) {
	queuePolicyLog(deviceID, domain, ip, policyDecision{blocked: blocked}, nil)
}

func queuePolicyLog(
	deviceID, domain, ip string,
	decision policyDecision,
	browsing *browsingLogMetadata,
) {
	if isShuttingDown.Load() {
		return
	}
	payload := logPayload{
		MessageID: newLogMessageID(), DeviceID: deviceID, Domain: domain, QueriedAt: time.Now().UTC(),
		// Private Relay is an observed system event, not a teacher block. Keep
		// it out of the teacher-policy block analytics while still sending the
		// DNS event to Core for attempt detection.
		Blocked: decision.blocked && decision.hasTeacherBlockMetadata(), IP: ip,
		Browsing: browsing,
	}
	if decision.hasTeacherBlockMetadata() {
		payload.BlockReason = decision.reason
		payload.BlockCategories = decision.categories
	}
	select {
	case logChan <- payload:
	default:
		slog.Warn("log: buffer full, dropping log", "domain", domain)
	}
}

func queueBrowsingMetadata(deviceID, domain, ip string, browsing *browsingLogMetadata) {
	if browsing == nil || isShuttingDown.Load() {
		return
	}
	payload := logPayload{
		MessageID: newLogMessageID(), DeviceID: deviceID, Domain: domain, QueriedAt: time.Now().UTC(),
		IP: ip, Browsing: browsing, BrowsingOnly: true,
	}
	select {
	case logChan <- payload:
	default:
		slog.Warn("log: buffer full, dropping browsing activity", "domain", domain)
	}
}

// queueDnsObservation deliberately has two deduplication boundaries. Raw DNS
// remains deduplicated by device/domain for existing diagnostics, while every
// confirmed cluster is delivered to Core's cluster-idempotent upsert path.
func queueDnsObservation(
	deviceID, domain, ip string,
	decision policyDecision,
	browsing *browsingLogMetadata,
) {
	browsing = browsingMetadataForDecision(domain, decision, browsing)
	rawAlreadySeen := seen(deviceID, domain)
	if !rawAlreadySeen {
		queuePolicyLog(deviceID, domain, ip, decision, browsing)
		return
	}
	if shouldDeliverBrowsingOnly(rawAlreadySeen, browsing) {
		queueBrowsingMetadata(deviceID, domain, ip, browsing)
	}
}

func shouldDeliverBrowsingOnly(rawAlreadySeen bool, browsing *browsingLogMetadata) bool {
	return rawAlreadySeen && browsing != nil
}

const (
	browserClassificationHeader       = "X-Vidi-DNS-Classification"
	browserConfidenceHeader           = "X-Vidi-DNS-Confidence"
	browserForegroundPackageHeader    = "X-Vidi-Foreground-Package"
	browserForegroundObservedAtHeader = "X-Vidi-Foreground-Observed-At"
	browserRootDomainHeader           = "X-Vidi-DNS-Root-Domain"
	browserSiteHeader                 = "X-Vidi-Browsing-Site"
	browserClusterStartedAtHeader     = "X-Vidi-DNS-Cluster-Started-At"
	browserClusterQueryCountHeader    = "X-Vidi-DNS-Cluster-Query-Count"
)

const (
	browsingMetadataMaxFutureSkew = 10 * time.Minute
	browsingMetadataMaxAge        = 24 * time.Hour
	browsingForegroundClusterGap  = 30 * time.Second
)

// browserMetadataFromHeaders accepts only a completed high-confidence browsing
// classification. Unknown/background metadata remains local diagnostics and
// ordinary raw DNS logging; it can never create a teacher-facing activity.
func browserMetadataFromHeaders(r *http.Request) *browsingLogMetadata {
	return browserMetadataFromHeadersAt(r, time.Now().UTC())
}

func browserMetadataFromHeadersAt(r *http.Request, receivedAt time.Time) *browsingLogMetadata {
	if strings.TrimSpace(r.Header.Get(browserClassificationHeader)) != "browsing" {
		return nil
	}
	confidence, err := strconv.Atoi(strings.TrimSpace(r.Header.Get(browserConfidenceHeader)))
	if err != nil || confidence < 80 || confidence > 100 {
		return nil
	}
	foregroundPackage := strings.TrimSpace(r.Header.Get(browserForegroundPackageHeader))
	if !safeAndroidPackageName(foregroundPackage) {
		return nil
	}
	root, rootOK := normalizeDNSName(strings.TrimSpace(r.Header.Get(browserRootDomainHeader)))
	site, siteOK := normalizeDNSName(strings.TrimSpace(r.Header.Get(browserSiteHeader)))
	if !rootOK || !siteOK || root == "." || site == "." || rootDomain(site) != site {
		return nil
	}
	foregroundAt, foregroundErr := strconv.ParseInt(
		strings.TrimSpace(r.Header.Get(browserForegroundObservedAtHeader)), 10, 64,
	)
	clusterStartedAt, clusterErr := strconv.ParseInt(
		strings.TrimSpace(r.Header.Get(browserClusterStartedAtHeader)), 10, 64,
	)
	queryCount, countErr := strconv.Atoi(strings.TrimSpace(r.Header.Get(browserClusterQueryCountHeader)))
	if foregroundErr != nil || clusterErr != nil || countErr != nil ||
		foregroundAt <= 0 || clusterStartedAt <= 0 || queryCount < 2 || queryCount > 50 {
		return nil
	}
	if !validBrowsingMetadataTimestamps(foregroundAt, clusterStartedAt, receivedAt) {
		return nil
	}
	return &browsingLogMetadata{
		Classification:           "browsing",
		Confidence:               confidence,
		ForegroundPackage:        foregroundPackage,
		ForegroundObservedAtUnix: foregroundAt,
		RootDomain:               root,
		Site:                     site,
		ClusterStartedAtUnix:     clusterStartedAt,
		DNSQueryCount:            queryCount,
	}
}

func validBrowsingMetadataTimestamps(foregroundAtMillis, clusterStartedAtMillis int64, receivedAt time.Time) bool {
	nowMillis := receivedAt.UTC().UnixMilli()
	oldestAllowed := nowMillis - browsingMetadataMaxAge.Milliseconds()
	latestAllowed := nowMillis + browsingMetadataMaxFutureSkew.Milliseconds()
	if foregroundAtMillis < oldestAllowed || clusterStartedAtMillis < oldestAllowed ||
		foregroundAtMillis > latestAllowed || clusterStartedAtMillis > latestAllowed {
		return false
	}
	// Android records these two fields from the same local clock. They need not
	// match exactly, but a foreground observation far from the DNS-cluster
	// start is not trustworthy enough for teacher-facing browsing activity.
	gap := foregroundAtMillis - clusterStartedAtMillis
	return gap >= -browsingForegroundClusterGap.Milliseconds() &&
		gap <= browsingForegroundClusterGap.Milliseconds()
}

func safeAndroidPackageName(value string) bool {
	if len(value) < 3 || len(value) > 255 || !strings.Contains(value, ".") {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, char := range label {
			allowed := (char >= 'a' && char <= 'z') ||
				(char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') || char == '_'
			if !allowed {
				return false
			}
		}
	}
	return true
}

// ── DoH handler ───────────────────────────────────────────────────────────────

const maxDNSMessageSize = 4096

// maxUpstreamDNSMessageSize is the DNS wire-format ceiling; DoH replies are not
// bound by the 4096-byte client query limit.
const maxUpstreamDNSMessageSize = 65535

func nxdomain(query *dns.Msg) []byte {
	reply := new(dns.Msg)
	dnsutil.SetReply(reply, query)
	reply.Rcode = dns.RcodeNameError
	_ = reply.Pack()
	return reply.Data
}

// getClientIP returns the monitored client's public address. Nginx is the
// only trusted forwarder in front of this service and overwrites any caller
// X-Forwarded-For header with its own RemoteAddr, so the first entry of the
// forwarded chain is authoritative whenever the direct peer is private. A
// public (untrusted) peer is returned verbatim so a direct caller cannot
// spoof a different source address.
func getClientIP(r *http.Request) string {
	addr := r.RemoteAddr
	ipStr := addr
	if host, _, err := net.SplitHostPort(addr); err == nil {
		ipStr = host
	}

	peerIP := net.ParseIP(ipStr)
	if peerIP == nil {
		// The upstream peer is not a routable address; never fabricate a
		// client identity from an unrecognizable RemoteAddr.
		return ""
	}

	if !peerIP.IsPrivate() && !peerIP.IsLoopback() {
		return ipStr
	}

	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return firstForwardedIP(xff)
	}
	return ipStr
}

// firstForwardedIP returns the client address from the leftmost valid entry
// of a comma-separated forwarded chain. Malformed entries are skipped so a
// single garbage element cannot poison the telemetry value while still
// honoring the first valid client recorded by the trusted proxy.
func firstForwardedIP(xff string) string {
	for _, entry := range strings.Split(xff, ",") {
		candidate := entry
		if host, _, err := net.SplitHostPort(strings.TrimSpace(entry)); err == nil {
			candidate = host
		}
		candidate = strings.Trim(strings.TrimSpace(candidate), "[]")
		if net.ParseIP(candidate) != nil {
			return candidate
		}
	}
	return ""
}

// verifyDeviceToken verifies a Vidi v1 HMAC-signed device token.
// It tries primarySecret first, then fallbackSecret if set.
// Returns the plain device UUID string on success.
func verifyDeviceToken(tokenStr, primarySecret, fallbackSecret string) (string, error) {
	parts := strings.Split(tokenStr, ".")
	if len(parts) != 3 || parts[0] != "v1" {
		return "", errors.New("invalid token format")
	}
	prefix := parts[0]
	deviceID := parts[1]
	signature := parts[2]
	msg := prefix + "." + deviceID

	checkHMAC := func(secret string) bool {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(msg))
		expected := hex.EncodeToString(mac.Sum(nil))
		return hmac.Equal([]byte(signature), []byte(expected))
	}

	if checkHMAC(primarySecret) {
		return deviceID, nil
	}
	if fallbackSecret != "" && checkHMAC(fallbackSecret) {
		return deviceID, nil
	}
	return "", errors.New("invalid token signature")
}

func validateSecretKey(secret string) error {
	normalized := strings.TrimSpace(secret)
	if normalized == "" {
		return errors.New("SECRET_KEY must not be blank")
	}
	if len(normalized) < 8 {
		return errors.New("SECRET_KEY must be at least 8 characters")
	}
	if strings.EqualFold(normalized, "changethisinproduction") {
		return errors.New("SECRET_KEY uses the insecure default value")
	}
	return nil
}

func validateDNSProxyAuthKey(secret string) error {
	if len(strings.TrimSpace(secret)) < 32 {
		return errors.New("DNS_PROXY_AUTH_KEY must be at least 32 characters")
	}
	return nil
}

func isUUIDString(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(value, "-", "")
	_, err := hex.DecodeString(compact)
	return err == nil && len(compact) == 32
}

func verifiedClientCertificateDeviceID(r *http.Request) (string, bool, error) {
	verify := strings.TrimSpace(r.Header.Get("X-Vidi-Client-Verify"))
	escapedCert := strings.TrimSpace(r.Header.Get("X-Vidi-Client-Cert"))
	if escapedCert == "" && verify != "SUCCESS" {
		// Nginx reports NONE for ordinary token-authenticated requests. Such a
		// request may continue through the Android-compatible path below.
		return "", false, nil
	}
	if verify != "SUCCESS" {
		return "", true, errors.New("client certificate was not verified")
	}
	if escapedCert == "" {
		return "", true, errors.New("verified client certificate is missing")
	}
	certPEM, err := url.PathUnescape(escapedCert)
	if err != nil {
		return "", true, fmt.Errorf("decode client certificate: %w", err)
	}
	block, rest := pem.Decode([]byte(certPEM))
	if block == nil || block.Type != "CERTIFICATE" || strings.TrimSpace(string(rest)) != "" {
		return "", true, errors.New("invalid client certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", true, fmt.Errorf("parse client certificate: %w", err)
	}
	commonName := strings.TrimSpace(cert.Subject.CommonName)
	if !isUUIDString(commonName) {
		return "", true, errors.New("client certificate CN is not a UUID")
	}
	return strings.ToLower(commonName), true, nil
}

const mtlsRequiredHeader = "X-Vidi-MTLS-Required"

func logDNSAuthFailure(r *http.Request, reason string, deviceID string) {
	fields := []any{"event_type", "dns.auth_rejected", "request_id", safeDNSRequestID(r), "reason", reason, "remote_addr", r.RemoteAddr}
	if deviceID != "" {
		fields = append(fields, "device_id", deviceID)
	}
	slog.Warn("DNS authentication rejected", fields...)
}

func safeDNSRequestID(r *http.Request) string {
	value := r.Header.Get("X-Request-ID")
	if len(value) > 128 {
		return ""
	}
	for _, char := range value {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("_.:-", char) {
			continue
		}
		return ""
	}
	return value
}

func dnsCertificateFailureReason(err error) string {
	if err == nil {
		return "invalid client certificate"
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "invalid client certificate PEM"):
		return "invalid certificate PEM"
	case strings.Contains(message, "client certificate CN"):
		return "invalid certificate CN"
	case strings.Contains(message, "not verified"):
		return "client certificate unverified"
	case strings.Contains(message, "missing"):
		return "client certificate missing"
	case strings.Contains(message, "decode client certificate"):
		return "invalid certificate encoding"
	case strings.Contains(message, "parse client certificate"):
		return "invalid certificate"
	default:
		return "invalid client certificate"
	}
}

func authenticateDoH(r *http.Request) (string, error) {
	if strings.HasPrefix(r.URL.Path, "/dns-query/") {
		return authenticateURLCredential(r)
	}
	proxyAuth := strings.TrimSpace(r.Header.Get(dnsProxyAuthHeader))
	hasProxyAssertion := proxyAuth != "" ||
		strings.TrimSpace(r.Header.Get(mtlsRequiredHeader)) != "" ||
		strings.TrimSpace(r.Header.Get("X-Vidi-Client-Verify")) != "" ||
		strings.TrimSpace(r.Header.Get("X-Vidi-Client-Cert")) != ""
	configuredProxyKey := strings.TrimSpace(os.Getenv("DNS_PROXY_AUTH_KEY"))
	trustedProxy := proxyAuth != "" && configuredProxyKey != "" && len(proxyAuth) == len(configuredProxyKey) &&
		subtle.ConstantTimeCompare([]byte(proxyAuth), []byte(configuredProxyKey)) == 1
	if hasProxyAssertion && !trustedProxy {
		logDNSAuthFailure(r, "untrusted proxy certificate assertion", "")
		return "", errAuthCertificate
	}

	mtlsRequired := strings.EqualFold(strings.TrimSpace(r.Header.Get(mtlsRequiredHeader)), "1")
	if mtlsRequired && strings.TrimSpace(r.Header.Get("X-Vidi-Client-Verify")) != "SUCCESS" {
		verify := strings.TrimSpace(r.Header.Get("X-Vidi-Client-Verify"))
		reason := "client certificate missing"
		if verify != "" && !strings.EqualFold(verify, "NONE") {
			reason = "client certificate unverified"
		}
		logDNSAuthFailure(r, reason, "")
		return "", errAuthCertificate
	}
	if trustedProxy {
		deviceID, present, err := verifiedClientCertificateDeviceID(r)
		if !present {
			logDNSAuthFailure(r, "trusted proxy did not provide a client certificate", "")
			return "", errAuthCertificate
		}
		if err != nil {
			logDNSAuthFailure(r, dnsCertificateFailureReason(err), deviceID)
			return "", errAuthCertificate
		}
		if !dohLimiter.allow(deviceID) {
			logDNSAuthFailure(r, "rate limit exceeded", deviceID)
			return "", errAuthRateLimit
		}
		authorized, authErr := deviceAuthorized(r.Context(), deviceID)
		if authErr != nil {
			logDNSAuthFailure(r, "authorization lookup failed", deviceID)
			return "", errAuthBackend
		}
		if !authorized {
			logDNSAuthFailure(r, "unknown or removed device", deviceID)
			return "", errAuthDeviceRejected
		}
		return deviceID, nil
	}

	rawHeader := strings.TrimSpace(r.Header.Get("X-Device-ID"))
	if rawHeader == "" {
		logDNSAuthFailure(r, "missing device token", "")
		return "", errAuthMissingDeviceID
	}
	deviceID, err := verifyDeviceToken(rawHeader, os.Getenv("SECRET_KEY"), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		// Invalid credentials share a bounded source-address bucket. They are
		// never inserted into the authenticated per-device map.
		if !dohPreAuthLimiter.allow("preauth:" + getClientIP(r)) {
			logDNSAuthFailure(r, "pre-auth rate limit exceeded", "")
			return "", errAuthRateLimit
		}
		logDNSAuthFailure(r, "invalid device token", "")
		return "", errAuthInvalidToken
	}
	if !dohLimiter.allow(deviceID) {
		logDNSAuthFailure(r, "rate limit exceeded", deviceID)
		return "", errAuthRateLimit
	}
	authorized, authErr := deviceAuthorized(r.Context(), deviceID)
	if authErr != nil {
		logDNSAuthFailure(r, "authorization lookup failed", deviceID)
		return "", errAuthBackend
	}
	if !authorized {
		logDNSAuthFailure(r, "unknown or removed device", deviceID)
		return "", errAuthDeviceRejected
	}
	return deviceID, nil
}

func readDNSMessage(r *http.Request) ([]byte, int, error) {
	switch r.Method {
	case http.MethodGet:
		query := r.URL.Query()
		values, ok := query["dns"]
		if !ok || len(values) != 1 || len(query) != 1 || values[0] == "" {
			return nil, http.StatusBadRequest, errors.New("dns query parameter is required")
		}
		encoded := values[0]
		body, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			body, err = base64.URLEncoding.DecodeString(encoded)
		}
		if err != nil || len(body) == 0 {
			return nil, http.StatusBadRequest, errors.New("invalid dns query parameter")
		}
		if len(body) > maxDNSMessageSize {
			return nil, http.StatusRequestEntityTooLarge, errors.New("dns message too large")
		}
		return body, 0, nil
	case http.MethodPost:
		contentType := strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0])
		if contentType != "application/dns-message" {
			return nil, http.StatusUnsupportedMediaType, errors.New("unsupported dns content type")
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxDNSMessageSize+1))
		if err != nil || len(body) == 0 {
			return nil, http.StatusBadRequest, errors.New("bad body")
		}
		if len(body) > maxDNSMessageSize {
			return nil, http.StatusRequestEntityTooLarge, errors.New("dns message too large")
		}
		return body, 0, nil
	default:
		return nil, http.StatusMethodNotAllowed, errors.New("method not allowed")
	}
}

// probeHeader marks a monitored-DNS health probe from the Android client.
const probeHeader = "X-Vidi-DNS-Probe"

// isProbeRequest reports whether the request carries the reserved probe
// header. The value is treated as boolean-ish ("1" enables it); any other
// value is ignored so a malformed client can never be gated by accident.
func isProbeRequest(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get(probeHeader)) == "1"
}

// validateProbeQuestion enforces the single fixed reserved probe question.
// Arbitrary queries carrying the probe header are rejected: the endpoint's
// probe capability must never be an open door for unfiltered traffic.
func validateProbeQuestion(msg *dns.Msg) error {
	if len(msg.Question) != 1 {
		return errors.New("probe must carry exactly one question")
	}
	q := msg.Question[0]
	name, ok := normalizeDNSName(q.Header().Name)
	if !ok || !strings.EqualFold(name, "vidi-health-check.invalid") {
		return errors.New("probe question name mismatch")
	}
	if rrType := dns.RRToType(q); rrType != dns.TypeA {
		return errors.New("probe question type mismatch")
	}
	if q.Header().Class != dns.ClassINET {
		return errors.New("probe question class mismatch")
	}
	return nil
}

func handleDoH(w http.ResponseWriter, r *http.Request) {
	deviceID, err := authenticateDoH(r)
	if err != nil {
		var status int
		switch {
		case errors.Is(err, errAuthMissingDeviceID):
			status = http.StatusBadRequest
		case errors.Is(err, errAuthRateLimit):
			status = http.StatusTooManyRequests
		case errors.Is(err, errAuthBackend):
			// Authorization database unavailable: infrastructure failure
			// (5xx), never a 401 that the client could mistake for
			// revocation. Fail closed on the query, but classify correctly.
			status = http.StatusServiceUnavailable
		default:
			// invalid token, mTLS failure, unknown/removed device -> 401
			status = http.StatusUnauthorized
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	clientIP := getClientIP(r)
	authLogger := slog.Default()
	if strings.HasPrefix(r.URL.Path, "/dns-query/") {
		authLogger = authLogger.With("dns_auth_mode", urlCredentialMode)
		// Remove the bearer before policy, upstream, and observation code runs.
		r.URL.Path = "/dns-query/" + deviceID + "/[REDACTED]"
		r.URL.RawPath = ""
		r.RequestURI = r.URL.Path
	}
	authLogger.Info("DNS request authenticated", "event_type", "dns.authenticated", "device_id", deviceID, "request_id", safeDNSRequestID(r), "method", r.Method)

	body, status, err := readDNSMessage(r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}

	msg := new(dns.Msg)
	msg.Data = body
	if err := msg.Unpack(); err != nil {
		http.Error(w, "invalid dns message", http.StatusBadRequest)
		return
	}
	if len(msg.Question) != 1 {
		http.Error(w, "exactly one question is required", http.StatusBadRequest)
		return
	}

	domain, ok := normalizeDNSName(msg.Question[0].Header().Name)
	if !ok {
		http.Error(w, "invalid dns question name", http.StatusBadRequest)
		return
	}

	// ── Monitored-DNS health probe ───────────────────────────────────────────
	// The Android client probes the real /dns-query path while in emergency
	// fallback (X-Vidi-DNS-Probe: 1). The header is honored ONLY when
	// authentication succeeded and the packet carries exactly the reserved
	// question; anything else with the header is rejected. A successful probe
	// answers 204 and NEVER creates browsing logs, policy events, cache
	// entries, or DNS-activity telemetry.
	if isProbeRequest(r) {
		if err := validateProbeQuestion(msg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Policy health is part of the probed path: a policy backend failure
		// must make the probe fail (fail-closed like real queries), while a
		// block decision is normal policy behavior and still means the probe
		// reached valid policy state.
		if _, err := evaluatePolicy(deviceID, domain); err != nil {
			slog.Error("DNS policy probe evaluation failed closed", "domain", domain, "err", err)
			http.Error(w, "DNS policy unavailable", http.StatusServiceUnavailable)
			return
		}
		// Upstream resolver health is the other dependency the probe must
		// exercise: a broken upstream keeps the probe failing.
		if _, err := forwardUpstream(msg); err != nil {
			slog.Error("DNS probe upstream error", "domain", domain, "err", err)
			http.Error(w, "upstream error", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if domain == "use-application-dns.net" {
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(nxdomain(msg))
		return
	}

	decision, err := evaluatePolicy(deviceID, domain)
	if err != nil || validatePolicyDecision(decision) != nil {
		slog.Error("DNS policy evaluation failed closed", "domain", domain, "err", err)
		http.Error(w, "DNS policy unavailable", http.StatusServiceUnavailable)
		return
	}

	browsing := browserMetadataFromHeaders(r)
	if decision.blocked {
		queueDnsObservation(deviceID, domain, clientIP, decision, browsing)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(nxdomain(msg))
		return
	}

	cKey := responseCacheKey(msg)
	if cKey != "" {
		if cached, age, ok := lookupCache(cKey); ok {
			prepared, prepErr := prepareCachedResponse(cached, age, msg.ID)
			if prepErr != nil {
				slog.Warn("cache: invalid cached DNS response", "key", cKey, "err", prepErr)
				cacheMu.Lock()
				delete(cache, cKey)
				cacheMu.Unlock()
			} else {
				queueDnsObservation(deviceID, domain, clientIP, policyDecision{}, browsing)
				w.Header().Set("Content-Type", "application/dns-message")
				_, _ = w.Write(prepared)
				return
			}
		}
	}

	reply, err := forwardUpstream(msg)
	if err != nil {
		slog.Error("upstream error", "event_type", "dns.upstream_failed", "device_id", deviceID, "request_id", safeDNSRequestID(r), "domain", domain, "err", err)
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}

	if ttl := minTTL(reply); cKey != "" && ttl > 0 {
		storeCache(cKey, reply.Data, ttl)
	}

	queueDnsObservation(deviceID, domain, clientIP, policyDecision{}, browsing)

	if err := reply.Pack(); err != nil {
		http.Error(w, "pack error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/dns-message")
	_, _ = w.Write(reply.Data)
}

// ── Main ──────────────────────────────────────────────────────────────────────

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "--configuration-preflight" {
			fmt.Fprintln(os.Stderr, "unsupported command")
			os.Exit(64)
		}
		if err := resolverPreflight(upstream, httpClient.Transport); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("vidi-configuration-preflight-v1")
		return
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "dns")
	slog.SetDefault(logger)

	if err := validateSecretKey(os.Getenv("SECRET_KEY")); err != nil {
		slog.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	if err := validateDNSProxyAuthKey(os.Getenv("DNS_PROXY_AUTH_KEY")); err != nil {
		slog.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	slog.Info("Vidi DNS proxy starting", "addr", listenAddr)

	var sentryFlushed bool

	if dsn := os.Getenv("SENTRY_DSN"); dsn != "" {
		if err := sentry.Init(sentry.ClientOptions{
			Dsn:              dsn,
			Environment:      os.Getenv("SENTRY_ENVIRONMENT"),
			SendDefaultPII:   false,
			AttachStacktrace: true,
			EnableTracing:    true,
			TracesSampleRate: envFloat("SENTRY_TRACES_SAMPLE_RATE", 0.1),
			EnableLogs:       true,
		}); err != nil {
			slog.Error("sentry.Init failed", "err", err)
		} else {
			defer sentry.Flush(2 * time.Second)
			sentryFlushed = true
			slog.Info("Sentry initialized")
		}
	}

	var err error
	categoryDB, err = openCategoryIndex(envOr("CATEGORY_INDEX_PATH", "/app/data/categories.db"))
	if err != nil {
		slog.Error("failed to initialize category index", "err", err)
		os.Exit(1)
	}
	defer func() {
		if err := categoryDB.close(); err != nil {
			slog.Error("category index close failed", "err", err)
		}
	}()

	if err := initializePolicy(initDB, refreshPolicy); err != nil {
		slog.Error("failed to initialize DNS policy", "err", err)
		os.Exit(1)
	}

	startLogWorker()
	startDnsLogStream()

	// Start background goroutines to periodically sweep expired entries from
	// the dedup and DNS response caches (keeping the hot path O(1)).
	stopCleaners := make(chan struct{})
	startDedupCleaner(stopCleaners)
	startCacheCleaner(stopCleaners)

	// Bound the rate-limiter map memory under device-ID floods.
	stopRatePruner := make(chan struct{})
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				dohLimiter.prune()
				dohPreAuthLimiter.prune()
				dohV2PreDBLimiter.prune()
			case <-stopRatePruner:
				return
			}
		}
	}()

	// The initial policy is loaded synchronously above. Later refresh failures
	// preserve the last valid maps through refreshPolicy's atomic swap behavior.
	policyCtx, cancelPolicy := context.WithCancel(context.Background())
	startPolicyListener(policyCtx)
	stopBlocks := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_ = refreshPolicy()
			case <-stopBlocks:
				return
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/dns-query", handleDoH)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		if categoryDB == nil || categoryDB.validate() != nil {
			http.Error(w, `{"status":"unhealthy","service":"dns-proxy","reason":"category_index"}`, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"dns-proxy"}`))
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		cacheMu.Lock()
		cacheSize := len(cache)
		cacheMu.Unlock()
		metricsMu.Lock()
		hits := cacheHits
		misses := cacheMisses
		stores := cacheStores
		metricsMu.Unlock()

		hitPct := 0.0
		if hits+misses > 0 {
			hitPct = float64(hits) / float64(hits+misses) * 100
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"cache_size":   cacheSize,
			"cache_hits":   hits,
			"cache_misses": misses,
			"cache_stores": stores,
			"hit_pct":      fmt.Sprintf("%.1f", hitPct),
		})
	})

	// Wrap with security headers middleware
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})

	sentryHandler := sentryhttp.New(sentryhttp.Options{Repanic: true})

	server := &http.Server{
		Addr:              listenAddr,
		Handler:           credentialSafeHandler(sentryHandler.Handle(handler)),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("dns-proxy listening", "addr", listenAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	slog.Info("shutting down dns-proxy")
	isShuttingDown.Store(true)

	close(stopBlocks)
	cancelPolicy()
	close(stopCleaners)
	close(stopRatePruner)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown failed", "err", err)
	}

	slog.Info("draining log buffer", "remaining", len(logChan))
	close(logChan)

	if dbPool != nil {
		dbPool.Close()
		slog.Info("database pool closed")
	}

	if sentryFlushed {
		slog.Info("dns-proxy stopped gracefully")
	}
}
