package api

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// While Relay carries an iPad's traffic, Relay resolves website names, so the
// iPad sends few lookups to Vidi DNS and teachers saw little or no activity.
// This worker copies the websites Relay saw into the same DNS activity
// teachers already read (dns_logs plus the live feed). It does not touch DNS
// health (last_dns_at) or IP telemetry: Relay traffic is not proof that the
// iPad's DNS settings work, and Relay health has its own evidence.

const (
	relayDNSActivityInterval = 20 * time.Second
	// relayDNSActivityLookback covers late Relay telemetry batches (flushed
	// every 10 s, retried for a few seconds).
	relayDNSActivityLookback = 10 * time.Minute
	// relayDNSActivityDedup matches the DNS service's per-device dedup window,
	// so a site shows up about as often whether DNS or Relay saw it.
	relayDNSActivityDedup = 5 * time.Minute
	relayDNSActivityBatch = 2000
)

type relayDNSCandidate struct {
	deviceID, studentID uuid.UUID
	bucket, firstSeen   time.Time
	hostname            string
	blocked, manual     bool
}

// relayDNSCandidatesQuery returns recent Relay websites that DNS activity has
// not recorded around the same time, oldest first. A log written by DNS or by
// an earlier run of this worker both count, which also makes it idempotent.
const relayDNSCandidatesQuery = `WITH recent AS (
 SELECT a.device_id, d.student_id, a.bucket_start, a.hostname, min(a.first_seen) AS first_seen,
  bool_or(a.decision='deny') AS blocked, bool_or(a.decision='deny' AND a.reason='manual') AS manual
 FROM relay_activity a JOIN devices d ON d.id=a.device_id
 WHERE a.bucket_start >= $1 AND a.hostname <> '' AND d.platform='ios' AND d.removed_at IS NULL AND d.student_id IS NOT NULL
 GROUP BY a.device_id, d.student_id, a.bucket_start, a.hostname)
SELECT r.device_id, r.student_id, r.bucket_start, r.first_seen, r.hostname, r.blocked, r.manual FROM recent r
WHERE NOT EXISTS (SELECT 1 FROM dns_logs l WHERE l.device_id=r.device_id AND l.domain=r.hostname
 AND l.queried_at > r.first_seen - $2::interval AND l.queried_at <= r.first_seen + interval '1 minute')
ORDER BY r.first_seen LIMIT $3`

func StartRelayDNSActivity(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(relayDNSActivityInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				attempt, cancel := context.WithTimeout(ctx, relayDNSActivityInterval)
				if _, err := copyRelayDNSActivity(attempt, time.Now()); err != nil {
					slog.Warn("Relay websites not copied to DNS activity", "service", "core", "event_type", "relay.dns_activity_failed", "err", err)
				}
				cancel()
			}
		}
	}()
}

// copyRelayDNSActivity copies one batch and returns how many logs it wrote.
func copyRelayDNSActivity(ctx context.Context, now time.Time) (int, error) {
	rows, err := dbForContext(ctx).Query(ctx, relayDNSCandidatesQuery,
		now.Add(-relayDNSActivityLookback), fmt.Sprintf("%d seconds", int(relayDNSActivityDedup.Seconds())), relayDNSActivityBatch)
	if err != nil {
		return 0, err
	}
	candidates := []relayDNSCandidate{}
	for rows.Next() {
		var c relayDNSCandidate
		if err := rows.Scan(&c.deviceID, &c.studentID, &c.bucket, &c.firstSeen, &c.hostname, &c.blocked, &c.manual); err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	// Candidates from one batch can't see each other's logs yet.
	written := map[string]time.Time{}
	count := 0
	for _, c := range candidates {
		// Private Relay bootstrap names are telemetry, not student activity.
		if isPrivateRelayBootstrapDomain(c.hostname) {
			continue
		}
		key := c.deviceID.String() + "|" + c.hostname
		if last, ok := written[key]; ok && c.firstSeen.Sub(last) < relayDNSActivityDedup {
			continue
		}
		// Category blocks carry no categories from Relay, so they are recorded
		// as blocked without a reason (shown as "other").
		reason := ""
		if c.blocked && c.manual {
			reason = "manual"
		}
		messageID := fmt.Sprintf("relay:%s:%d:%s", c.deviceID, c.bucket.Unix(), c.hostname)
		logID, queriedAt, created, err := insertDnsLogWithMetadata(ctx, messageID, c.deviceID, c.hostname, c.blocked, c.firstSeen.UTC(), reason, nil)
		if err != nil {
			return count, err
		}
		written[key] = c.firstSeen
		if !created {
			continue
		}
		count++
		broadcastDnsLog(ctx, c.deviceID, c.studentID, logID, c.hostname, c.blocked, reason, nil, queriedAt)
	}
	if count > 0 {
		maybeCleanDnsLogReceipts()
	}
	return count, nil
}
