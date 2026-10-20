package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/net/publicsuffix"
)

var dnsApiKey = os.Getenv("DNS_API_KEY")
var ipIntelSem = make(chan struct{}, 100)
var errPermanentDnsLog = errors.New("permanent DNS log rejection")

// Test seams for IP enrichment. Production always calls intel.Lookup. The
// indirection lets tests assert on the enrichment path without driving the
// real ipapi.is HTTP client.
var (
	intelLookupFunc = intel.Lookup
	runDNSIntel     = SafeGo
	// recordDNSActivityFunc is a narrow test seam around the durable DNS
	// contact write. Production always uses recordDNSActivity directly.
	recordDNSActivityFunc = recordDNSActivity
)

// deviceToStudentCache avoids resolving the same authenticated DNS device on
// every query. The platform belongs with the student ID because DNS telemetry
// semantics depend on both values.
var deviceToStudentCache sync.Map
var dnsReceiptCleanupMu sync.Mutex
var dnsReceiptLastCleanup time.Time

type dnsDeviceIdentity struct {
	studentID uuid.UUID
	platform  string
}

func nullableBlockReason(reason string) *string {
	if reason == "" {
		return nil
	}
	return &reason
}

func validateDnsBlockMetadata(req DnsLogRequest) error {
	if req.BlockReason != "" && req.BlockReason != "manual" && req.BlockReason != "category" {
		return fmt.Errorf("invalid block_reason")
	}
	seen := make(map[string]struct{}, len(req.BlockCategories))
	for _, category := range req.BlockCategories {
		if category == "" || len(category) > 64 || strings.TrimSpace(category) != category ||
			strings.ContainsAny(category, "\x00\r\n") {
			return fmt.Errorf("invalid block category")
		}
		if _, ok := seen[category]; ok {
			return fmt.Errorf("duplicate block category")
		}
		if _, ok := categoryExists(category); !ok {
			return fmt.Errorf("unknown block category")
		}
		seen[category] = struct{}{}
	}
	if !req.Blocked && (req.BlockReason != "" || len(req.BlockCategories) > 0) {
		return fmt.Errorf("unblocked DNS logs cannot carry block metadata")
	}
	if req.BlockReason == "category" && len(req.BlockCategories) == 0 {
		return fmt.Errorf("category block reason requires categories")
	}
	if req.BlockReason == "" && len(req.BlockCategories) > 0 {
		return fmt.Errorf("block categories require a block reason")
	}
	return nil
}

type DnsLogRequest struct {
	DeviceID        string                    `json:"device_id"`
	Domain          string                    `json:"domain"`
	QueriedAt       *time.Time                `json:"queried_at,omitempty"`
	Blocked         bool                      `json:"blocked"`
	IP              string                    `json:"ip"`
	BlockReason     string                    `json:"block_reason,omitempty"`
	BlockCategories []string                  `json:"block_categories,omitempty"`
	Browsing        *BrowsingActivityMetadata `json:"browsing,omitempty"`
	// BrowsingOnly is used when the DNS proxy's raw domain dedup has already
	// recorded diagnostics, but a new confirmed browsing cluster still needs
	// Core's idempotent activity upsert.
	BrowsingOnly bool `json:"browsing_only,omitempty"`
}

// BrowsingActivityMetadata is sent only for a locally high-confidence Android
// browser DNS cluster. It intentionally excludes full URLs, URL paths,
// titles, payloads, and raw foreground-app event histories.
type BrowsingActivityMetadata struct {
	Classification                 string `json:"classification"`
	Confidence                     int    `json:"confidence"`
	ForegroundPackage              string `json:"foreground_package"`
	ForegroundObservedAtUnixMillis int64  `json:"foreground_observed_at_unix_ms"`
	RootDomain                     string `json:"root_domain"`
	Site                           string `json:"site"`
	ClusterStartedAtUnixMillis     int64  `json:"cluster_started_at_unix_ms"`
	DNSQueryCount                  int    `json:"dns_query_count"`
}

// BrowsingActivityEvent is the authoritative persisted browsing cluster sent
// to teacher dashboards. The ID comes from browsing_activities, so repeated
// observations of one cluster retain one event identity.
type BrowsingActivityEvent struct {
	ID                int       `json:"id"`
	DeviceID          uuid.UUID `json:"device_id"`
	Site              string    `json:"site"`
	Classification    string    `json:"classification"`
	Confidence        int       `json:"confidence"`
	ForegroundPackage string    `json:"foreground_package"`
	StartedAt         time.Time `json:"started_at"`
	LastObservedAt    time.Time `json:"last_observed_at"`
	DNSQueryCount     int       `json:"dns_query_count"`
}

type DnsLogResponse struct {
	ID              int       `json:"id"`
	DeviceID        string    `json:"device_id"`
	Domain          string    `json:"domain"`
	QueriedAt       time.Time `json:"queried_at"`
	Blocked         bool      `json:"blocked"`
	BlockReason     string    `json:"block_reason,omitempty"`
	BlockCategories []string  `json:"block_categories,omitempty"`
}

func processDnsLogEntry(ctx context.Context, req DnsLogRequest) (DnsLogResponse, error) {
	return processDnsLogEntryWithMessageID(ctx, req, "")
}

func processDnsLogEntryWithMessageID(
	ctx context.Context,
	req DnsLogRequest,
	messageID string,
) (DnsLogResponse, error) {
	var resp DnsLogResponse

	deviceID, err := uuid.Parse(req.DeviceID)
	if err != nil {
		return resp, fmt.Errorf("%w: invalid device_id: %v", errPermanentDnsLog, err)
	}

	queriedAt := time.Now().UTC()
	if req.QueriedAt != nil && !req.QueriedAt.IsZero() {
		queriedAt = req.QueriedAt.UTC()
	}
	if err := validateDnsBlockMetadata(req); err != nil {
		return resp, fmt.Errorf("%w: %v", errPermanentDnsLog, err)
	}
	if req.BrowsingOnly && (req.Browsing == nil || req.Blocked || req.BlockReason != "" || len(req.BlockCategories) > 0) {
		return resp, fmt.Errorf("%w: invalid browsing-only DNS log", errPermanentDnsLog)
	}
	if err := sanitizeBrowsingAttachment(&req); err != nil {
		return resp, fmt.Errorf("%w: %v", errPermanentDnsLog, err)
	}
	if err := validateBrowsingActivityMetadata(req.Browsing, queriedAt); err != nil {
		return resp, fmt.Errorf("%w: %v", errPermanentDnsLog, err)
	}

	// 1. Resolve device once. The platform determines whether an exact Private
	// Relay bootstrap query is special telemetry or ordinary DNS activity.
	var device dnsDeviceIdentity
	if cached, ok := deviceToStudentCache.Load(deviceID); ok {
		device = cached.(dnsDeviceIdentity)
	} else {
		err = dbForContext(ctx).QueryRow(ctx,
			"SELECT student_id, platform FROM devices WHERE id = $1 AND removed_at IS NULL", deviceID,
		).Scan(&device.studentID, &device.platform)

		if errors.Is(err, pgx.ErrNoRows) {
			// Device not found — attempt auto-enrollment
			autoStudentID, autoErr := tryAutoEnroll(ctx, deviceID)
			if errors.Is(autoErr, pgx.ErrNoRows) {
				return resp, fmt.Errorf("%w: device not found", errPermanentDnsLog)
			}
			if autoErr != nil {
				return resp, fmt.Errorf("auto-enroll dns device: %w", autoErr)
			}
			device = dnsDeviceIdentity{studentID: autoStudentID, platform: "ios"}
		} else if err != nil {
			// A database outage is retryable; only a missing device is permanent.
			return resp, fmt.Errorf("resolve dns device: %w", err)
		}
		deviceToStudentCache.Store(deviceID, device)
	}
	studentID := device.studentID
	if req.Browsing != nil && device.platform != "android" {
		return resp, fmt.Errorf("%w: browser-aware DNS metadata is Android-only", errPermanentDnsLog)
	}
	if req.BrowsingOnly {
		activity, err := upsertBrowsingActivity(ctx, deviceID, req.Browsing, queriedAt)
		if err != nil {
			slog.Error("dns_log: browsing-only activity persistence failed", "device_id", deviceID, "err", err)
			return resp, fmt.Errorf("browsing activity persistence failed: %w", err)
		}
		broadcastBrowsingActivity(ctx, studentID, activity)
		return DnsLogResponse{
			DeviceID:  deviceID.String(),
			Domain:    req.Domain,
			QueriedAt: queriedAt,
		}, nil
	}
	iosPrivateRelayAttempt := isIOSPrivateRelayAttempt(req.Domain, device.platform)

	// 2. Insert once. Stream retries reuse message_id, so the receipt table
	// returns the original result without repeating broadcasts or enrichment.
	logID, queriedAt, created, err := insertDnsLogWithMetadata(
		ctx,
		messageID,
		deviceID,
		req.Domain,
		req.Blocked,
		queriedAt,
		req.BlockReason,
		req.BlockCategories,
	)
	if err != nil {
		if errors.Is(err, errPermanentDnsLog) {
			return resp, err
		}
		slog.Error("failed to insert dns log", "err", err)
		return resp, fmt.Errorf("internal server error")
	}
	if created {
		maybeCleanDnsLogReceipts()
	}

	// 3. Keep iOS Private Relay bootstrap attempts separate from normal DNS
	// health. These queries prove an attempted relay bootstrap, not that
	// browsing DNS is flowing through Vidi. All other events, including the
	// same domain from Android, remain normal DNS activity.
	if iosPrivateRelayAttempt {
		// Run on retry too: a failed update after the receipt was inserted must
		// be repairable with that receipt's original query timestamp. GREATEST
		// makes duplicate deliveries harmless.
		if err := recordPrivateRelayAttempt(ctx, deviceID, queriedAt); err != nil {
			slog.Error("dns_log: private relay attempt update failed", "device_id", deviceID, "err", err)
			return resp, fmt.Errorf("private relay attempt persistence failed: %w", err)
		}
	} else {
		// A receipt/log can outlive a failed activity write, so a retry must
		// reach this step before the stream is allowed to acknowledge the
		// message. The receipt's queried_at is authoritative for duplicates;
		// never use the retry arrival time.
		if err := recordDNSActivityFunc(ctx, deviceID, queriedAt); err != nil {
			slog.Error("dns_log: dns activity update failed",
				"device_id", deviceID,
				"message_id", messageID,
				"queried_at", queriedAt,
				"err", err,
			)
			return resp, fmt.Errorf("dns activity persistence failed: %w", err)
		}

		// Normal DNS activity is sufficient evidence that DNS silence ended.
		// This is deliberately before IP enrichment and independent of req.IP,
		// so a missing or unusable client IP cannot prevent silent-state recovery.
	}

	// A successful raw DNS receipt may outlive a transient browsing-activity
	// write failure. The activity upsert is deliberately idempotent, so retry
	//ing the same DNS stream message repairs it without duplicate visits.
	if req.Browsing != nil {
		activity, err := upsertBrowsingActivity(ctx, deviceID, req.Browsing, queriedAt)
		if err != nil {
			slog.Error("dns_log: browsing activity persistence failed", "device_id", deviceID, "err", err)
			return resp, fmt.Errorf("browsing activity persistence failed: %w", err)
		}
		broadcastBrowsingActivity(ctx, studentID, activity)
	}

	if !created {
		return DnsLogResponse{
			ID:              logID,
			DeviceID:        deviceID.String(),
			Domain:          req.Domain,
			QueriedAt:       queriedAt,
			Blocked:         req.Blocked,
			BlockReason:     req.BlockReason,
			BlockCategories: req.BlockCategories,
		}, nil
	}

	// 4. Record client IP telemetry. last_dns_at is refreshed independently of
	// IP data or management contact — DNS traffic must never refresh
	// management online state.
	// An iOS Private Relay bootstrap attempt is telemetry only. It must not
	// alter IP telemetry or be mistaken for a network-risk signal.
	// Android queries to the same names retain normal IP telemetry.
	if req.IP != "" && !iosPrivateRelayAttempt {
		// Only a changed IP is written and enriched: this runs for every new
		// DNS log, and each lookup counts against the ipapi.is quota.
		tag, err := dbForContext(ctx).Exec(ctx,
			"UPDATE devices SET last_ip = $1 WHERE id = $2 AND last_ip IS DISTINCT FROM $1",
			req.IP, deviceID,
		)
		if err != nil {
			slog.Error("dns_log: last_ip update failed", "device_id", deviceID, "err", err)
		}
		ipChanged := err == nil && tag.RowsAffected() > 0

		// IP telemetry enrichment (async, semaphore-bounded)
		pool := dbForContext(ctx)
		// Same IP as before: its ASN was already looked up.
		if ipChanged {
			select {
			case ipIntelSem <- struct{}{}:
				runDNSIntel(func() {
					defer func() { <-ipIntelSem }()
					bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					bgCtx = withDBPool(bgCtx, pool)
					ip := normalizedClientIP(req.IP)
					if !intel.IsPrivate(ip) {
						info, err := intelLookupFunc(bgCtx, ip)
						if err != nil {
							slog.Error("dns_log: IP lookup failed", "ip", ip, "err", err)
						}
						if err == nil && info != nil {
							if _, dberr := dbForContext(bgCtx).Exec(bgCtx,
								"UPDATE devices SET last_asn = $1, last_ip_type = $2 WHERE id = $3",
								info.ASN, info.IPType, deviceID,
							); dberr != nil {
								slog.Error("dns_log: ASN update failed", "device_id", deviceID, "err", dberr)
							}
						}
					}
				})
			default:
				// Drop lookup if overloaded (graceful degradation)
			}
		}
	}

	// 5. Broadcast DNS log to teacher via WebSocket
	broadcastDnsLog(ctx, deviceID, studentID, logID, req.Domain, req.Blocked, req.BlockReason, req.BlockCategories, queriedAt)

	resp = DnsLogResponse{
		ID:              logID,
		DeviceID:        deviceID.String(),
		Domain:          req.Domain,
		QueriedAt:       queriedAt,
		Blocked:         req.Blocked,
		BlockReason:     req.BlockReason,
		BlockCategories: req.BlockCategories,
	}

	return resp, nil
}

const (
	browsingMetadataMaxFutureSkew = 10 * time.Minute
	browsingMetadataMaxAge        = 24 * time.Hour
	browsingForegroundClusterGap  = 30 * time.Second
)

func validateBrowsingActivityMetadata(metadata *BrowsingActivityMetadata, observedAt time.Time) error {
	if metadata == nil {
		return nil
	}
	if metadata.Classification != "browsing" || metadata.Confidence < 80 || metadata.Confidence > 100 {
		return fmt.Errorf("invalid browsing classification")
	}
	if !safeAndroidPackageName(metadata.ForegroundPackage) {
		return fmt.Errorf("invalid browsing foreground package")
	}
	if metadata.ForegroundObservedAtUnixMillis <= 0 || metadata.ClusterStartedAtUnixMillis <= 0 {
		return fmt.Errorf("invalid browsing timestamp")
	}
	if !validBrowsingMetadataTimestamps(
		metadata.ForegroundObservedAtUnixMillis,
		metadata.ClusterStartedAtUnixMillis,
		observedAt,
	) {
		return fmt.Errorf("browsing timestamp is outside accepted correlation bounds")
	}
	if metadata.DNSQueryCount < 2 || metadata.DNSQueryCount > 50 {
		return fmt.Errorf("invalid browsing DNS query count")
	}
	root, rootOK := normalizedRegistrableDomain(metadata.RootDomain)
	site, siteOK := normalizedRegistrableDomain(metadata.Site)
	if !rootOK || !siteOK || root != metadata.RootDomain || site != metadata.Site {
		return fmt.Errorf("invalid browsing domain")
	}
	return nil
}

func validBrowsingMetadataTimestamps(foregroundAtMillis, clusterStartedAtMillis int64, observedAt time.Time) bool {
	nowMillis := observedAt.UTC().UnixMilli()
	oldestAllowed := nowMillis - browsingMetadataMaxAge.Milliseconds()
	latestAllowed := nowMillis + browsingMetadataMaxFutureSkew.Milliseconds()
	if foregroundAtMillis < oldestAllowed || clusterStartedAtMillis < oldestAllowed ||
		foregroundAtMillis > latestAllowed || clusterStartedAtMillis > latestAllowed {
		return false
	}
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

func normalizedRegistrableDomain(value string) (string, bool) {
	normalized := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
	if normalized == "" || len(normalized) > 253 {
		return "", false
	}
	for _, label := range strings.Split(normalized, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", false
		}
		for _, char := range label {
			allowed := (char >= 'a' && char <= 'z') ||
				(char >= '0' && char <= '9') || char == '-'
			if !allowed {
				return "", false
			}
		}
	}
	registrable, err := publicsuffix.EffectiveTLDPlusOne(normalized)
	return registrable, err == nil
}

func upsertBrowsingActivity(
	ctx context.Context,
	deviceID uuid.UUID,
	metadata *BrowsingActivityMetadata,
	observedAt time.Time,
) (BrowsingActivityEvent, error) {
	var activity BrowsingActivityEvent
	if metadata == nil {
		return activity, errors.New("browsing activity metadata is required")
	}
	startedAt := time.UnixMilli(metadata.ClusterStartedAtUnixMillis).UTC()
	err := dbForContext(ctx).QueryRow(ctx,
		`INSERT INTO browsing_activities
			 (device_id, site, classification, confidence, foreground_package, started_at, last_observed_at, dns_query_count)
			 VALUES ($1, $2, 'browsing', $3, $4, $5, $6, $7)
		 ON CONFLICT (device_id, site, foreground_package, started_at)
			 DO UPDATE SET
			   confidence = GREATEST(browsing_activities.confidence, EXCLUDED.confidence),
			   last_observed_at = GREATEST(browsing_activities.last_observed_at, EXCLUDED.last_observed_at),
			   dns_query_count = GREATEST(browsing_activities.dns_query_count, EXCLUDED.dns_query_count)
			 RETURNING id, device_id, site, classification, confidence, foreground_package,
			           started_at, last_observed_at, dns_query_count`,
		deviceID,
		metadata.Site,
		metadata.Confidence,
		metadata.ForegroundPackage,
		startedAt,
		observedAt,
		metadata.DNSQueryCount,
	).Scan(
		&activity.ID,
		&activity.DeviceID,
		&activity.Site,
		&activity.Classification,
		&activity.Confidence,
		&activity.ForegroundPackage,
		&activity.StartedAt,
		&activity.LastObservedAt,
		&activity.DNSQueryCount,
	)
	return activity, err
}

// recordDNSActivity durably records the timestamp of an accepted DNS event.
// The write is intentionally monotonic: delayed or retried events may never
// move last_dns_at backwards. RowsAffected is part of the contract because a
// successful SQL execution that touched no device is not successful DNS
// activity persistence.
func recordDNSActivity(ctx context.Context, deviceID uuid.UUID, queriedAt time.Time) error {
	tag, err := dbForContext(ctx).Exec(ctx,
		`UPDATE devices SET last_dns_at = GREATEST(COALESCE(last_dns_at, $1), $1)
		 WHERE id = $2 AND removed_at IS NULL`,
		queriedAt, deviceID,
	)
	if err != nil {
		return fmt.Errorf("update last_dns_at: %w", err)
	}
	if rows := tag.RowsAffected(); rows != 1 {
		return fmt.Errorf("update last_dns_at affected %d rows", rows)
	}
	return nil
}

func isPrivateRelayBootstrapDomain(domain string) bool {
	switch strings.TrimSuffix(strings.ToLower(domain), ".") {
	case "mask.icloud.com", "mask-h2.icloud.com":
		return true
	default:
		return false
	}
}

func isIOSPrivateRelayAttempt(domain, platform string) bool {
	return platform == "ios" && isPrivateRelayBootstrapDomain(domain)
}

// recordPrivateRelayAttempt records only the observed bootstrap query. It
// deliberately does not state that the current device setting is enabled.
func recordPrivateRelayAttempt(ctx context.Context, deviceID uuid.UUID, queriedAt time.Time) error {
	_, err := dbForContext(ctx).Exec(ctx,
		`UPDATE devices
		 SET last_private_relay_attempt_at = GREATEST(COALESCE(last_private_relay_attempt_at, $1), $1)
		 WHERE id = $2 AND platform = 'ios' AND removed_at IS NULL`,
		queriedAt, deviceID,
	)
	if err != nil {
		return fmt.Errorf("update last_private_relay_attempt_at: %w", err)
	}
	return nil
}

func insertDnsLog(
	ctx context.Context,
	messageID string,
	deviceID uuid.UUID,
	domain string,
	blocked bool,
	queriedAt time.Time,
) (int, time.Time, bool, error) {
	return insertDnsLogWithMetadata(ctx, messageID, deviceID, domain, blocked, queriedAt, "", nil)
}

func insertDnsLogWithMetadata(
	ctx context.Context,
	messageID string,
	deviceID uuid.UUID,
	domain string,
	blocked bool,
	queriedAt time.Time,
	blockReason string,
	blockCategories []string,
) (int, time.Time, bool, error) {
	var categoriesJSON []byte
	if blockCategories != nil {
		var err error
		categoriesJSON, err = json.Marshal(blockCategories)
		if err != nil {
			return 0, time.Time{}, false, err
		}
	}
	if messageID == "" {
		var logID int
		err := dbForContext(ctx).QueryRow(ctx,
			`INSERT INTO dns_logs
			 (device_id, domain, blocked, queried_at, block_reason, block_categories)
			 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			deviceID, domain, blocked, queriedAt, nullableBlockReason(blockReason), categoriesJSON,
		).Scan(&logID)
		return logID, queriedAt, true, err
	}

	var logID int
	var storedAt time.Time
	err := dbForContext(ctx).QueryRow(ctx,
		// The log id is reserved up front: sibling CTEs can't see each other's
		// rows, so updating the receipt after the insert never matched, every
		// delivery looked like a duplicate (no live broadcast, no IP telemetry,
		// no receipt cleanup) and receipts kept log_id 0.
		`WITH claimed AS (
		     INSERT INTO dns_log_receipts
			 (message_id, log_id, device_id, domain, blocked, queried_at, block_reason, block_categories)
		     VALUES ($1, nextval(pg_get_serial_sequence('dns_logs', 'id')), $2, $3, $4, $5, $6, $7)
		     ON CONFLICT (message_id) DO NOTHING
		     RETURNING log_id, queried_at
		 ), inserted AS (
			     INSERT INTO dns_logs (id, device_id, domain, blocked, queried_at, block_reason, block_categories)
			     SELECT log_id, $2, $3, $4, $5, $6, $7 FROM claimed
		     RETURNING id, queried_at
		 )
		 SELECT id, queried_at FROM inserted`,
		messageID, deviceID, domain, blocked, queriedAt, nullableBlockReason(blockReason), categoriesJSON,
	).Scan(&logID, &storedAt)
	if err == nil {
		return logID, storedAt, true, nil
	}

	// A conflicting insert may have waited for another transaction. Query in
	// a new statement so Read Committed sees that transaction's receipt.
	var storedDeviceID uuid.UUID
	var storedDomain string
	var storedBlocked bool
	var storedReason *string
	var storedCategories []byte
	err = dbForContext(ctx).QueryRow(ctx,
		`SELECT log_id, device_id, domain, blocked, queried_at, block_reason, block_categories
		 FROM dns_log_receipts
		 WHERE message_id = $1`,
		messageID,
	).Scan(&logID, &storedDeviceID, &storedDomain, &storedBlocked, &storedAt, &storedReason, &storedCategories)
	if err != nil {
		return 0, time.Time{}, false, err
	}
	requestedReason := nullableBlockReason(blockReason)
	if storedDeviceID != deviceID || storedDomain != domain || storedBlocked != blocked ||
		(storedReason == nil && requestedReason != nil) ||
		(storedReason != nil && requestedReason == nil) ||
		(storedReason != nil && requestedReason != nil && *storedReason != *requestedReason) ||
		!bytes.Equal(storedCategories, categoriesJSON) {
		return 0, time.Time{}, false, fmt.Errorf(
			"%w: message_id reused with different payload",
			errPermanentDnsLog,
		)
	}
	return logID, storedAt, false, nil
}

func maybeCleanDnsLogReceipts() {
	dnsReceiptCleanupMu.Lock()
	if time.Since(dnsReceiptLastCleanup) < time.Hour {
		dnsReceiptCleanupMu.Unlock()
		return
	}
	dnsReceiptLastCleanup = time.Now()
	dnsReceiptCleanupMu.Unlock()

	pool := db.Pool
	SafeGo(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := cleanDnsLogReceipts(ctx, pool); err != nil {
			slog.Error("dns receipt cleanup failed", "err", err)
		}
	})
}

// cleanDnsLogReceipts deletes in batches: cleanup never ran before 73398c9,
// so the first runs after upgrading face a large backlog.
func cleanDnsLogReceipts(ctx context.Context, pool db.DB) (pgconn.CommandTag, error) {
	for {
		tag, err := pool.Exec(ctx,
			"DELETE FROM dns_log_receipts WHERE message_id IN (SELECT message_id FROM dns_log_receipts WHERE created_at < now() - INTERVAL '7 days' LIMIT 10000)",
		)
		if err != nil || tag.RowsAffected() < 10000 || ctx.Err() != nil {
			return tag, err
		}
	}
}

func HandleDnsLog(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 4096)

	if !requireDnsKeyAuth(w, r) {
		return
	}

	var req DnsLogRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	resp, err := processDnsLogEntry(r.Context(), req)
	if err != nil {
		if strings.Contains(err.Error(), "device not found") {
			http.Error(w, "device not found", http.StatusNotFound)
		} else if errors.Is(err, errPermanentDnsLog) {
			http.Error(w, "invalid DNS log metadata", http.StatusBadRequest)
		} else {
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data": resp,
	})
}

// tryAutoEnroll returns pgx.ErrNoRows when no eligible reservation exists.
func tryAutoEnroll(ctx context.Context, deviceID uuid.UUID) (uuid.UUID, error) {
	var studentID uuid.UUID
	now := time.Now()
	err := dbForContext(ctx).QueryRow(ctx,
		`WITH eligible AS (
		    SELECT id, student_id, ios_dns_config
		    FROM enrollment_tokens
		    WHERE pre_device_id = $1
		      AND (target_platform = 'ios' OR target_platform IS NULL)
		      AND COALESCE(ios_dns_config->>'auth_mode','mtls_legacy') <> 'url_credential_v2'
		      AND used_at IS NULL
		      AND expires_at > $2
		    FOR UPDATE
		), inserted AS (
			INSERT INTO devices (id, student_id, udid, platform, last_management_checkin, ios_dns_config)
			SELECT $1, student_id, $3, 'ios', $2, ios_dns_config
		    FROM eligible
		    ON CONFLICT DO NOTHING
		    RETURNING id
		), consumed AS (
		    UPDATE enrollment_tokens AS token
		    SET used_at = $2, device_id = $1
		    FROM eligible, inserted
		    WHERE token.id = eligible.id
		      AND inserted.id = $1
		      AND token.used_at IS NULL
		    RETURNING eligible.student_id
		)
		SELECT student_id FROM consumed`,
		deviceID, now, deviceID.String(),
	).Scan(&studentID)
	if err != nil {
		slog.Warn("auto-enroll: atomic consume unavailable", "device_id", deviceID, "err", err)
		return uuid.Nil, err
	}

	slog.Info("auto-enrolled device via dns log", "device_id", deviceID, "student_id", studentID)
	return studentID, nil
}

func broadcastDnsLog(
	ctx context.Context,
	deviceID, studentID uuid.UUID,
	logID int,
	domain string,
	blocked bool,
	blockReason string,
	blockCategories []string,
	ts time.Time,
) {
	data := map[string]interface{}{
		"id":         logID,
		"device_id":  deviceID.String(),
		"domain":     domain,
		"queried_at": ts.Format(time.RFC3339),
		"blocked":    blocked,
	}
	if blockReason != "" {
		data["block_reason"] = blockReason
	}
	if blockCategories != nil {
		data["block_categories"] = blockCategories
	}
	broadcastToOwningTeacher(ctx, studentID, "dns_log", data)
}

func broadcastBrowsingActivity(ctx context.Context, studentID uuid.UUID, activity BrowsingActivityEvent) {
	broadcastToOwningTeacher(ctx, studentID, "browsing_activity", activity)
}

func broadcastToOwningTeacher(ctx context.Context, studentID uuid.UUID, eventType string, data any) {
	// The student's created_by account is the same ownership boundary used by
	// the existing raw DNS event. Keep semantic event delivery behind one path
	// so a new event cannot accidentally broaden teacher visibility.
	var teacherID uuid.UUID
	err := dbForContext(ctx).QueryRow(ctx,
		"SELECT created_by FROM users WHERE id = $1", studentID,
	).Scan(&teacherID)
	if err != nil {
		slog.Error("broadcast event: failed to find teacher", "event_type", eventType, "student_id", studentID, "err", err)
		return
	}

	payload := map[string]any{
		"type": eventType,
		"data": data,
	}
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(payload))
}
