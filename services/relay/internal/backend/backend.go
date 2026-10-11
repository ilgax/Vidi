// Package backend performs asynchronous policy refresh and replay-safe ingestion.
// It is deliberately absent from the CONNECT forwarding call graph.
package backend

import (
	"context"
	"crypto/sha256"
	"dns/categorydata"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/netip"
	"relay/internal/activity"
	"relay/internal/policycache"
	"relay/internal/statefile"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errInvalidBatch = errors.New("invalid relay activity batch")

func Validate(b activity.Batch, now time.Time) error {
	if _, err := uuid.Parse(b.ID); err != nil {
		return errInvalidBatch
	}
	if len(b.Buckets) == 0 || len(b.Buckets) > 256 || b.Created.Before(now.Add(-24*time.Hour)) || b.Created.After(now.Add(5*time.Minute)) {
		return errInvalidBatch
	}
	for _, v := range b.Buckets {
		if id, err := uuid.Parse(v.Device); err != nil || id == uuid.Nil {
			return errInvalidBatch
		}
		if v.Hostname != "" {
			normalized, err := categorydata.NormalizeDomain(v.Hostname)
			if err != nil || normalized != v.Hostname {
				return errInvalidBatch
			}
		}
		if v.IP != "" {
			if _, err := netip.ParseAddr(v.IP); err != nil {
				return errInvalidBatch
			}
		}
		if v.IP == "" && v.Hostname == "" {
			return errInvalidBatch
		}
		if v.Transport != "tcp" && v.Transport != "udp" || v.Decision != "allow" && v.Decision != "deny" {
			return errInvalidBatch
		}
		switch v.Reason {
		case "allow", "manual", "category", "private_relay", "policy_unavailable", "category_unavailable", "ip_only", "unclassified":
		default:
			return errInvalidBatch
		}
		switch v.PolicyState {
		case "healthy", "last_known_good", "fail_open":
		default:
			return errInvalidBatch
		}
		if v.Start != v.Start.Truncate(time.Minute) || v.Start.Before(now.Add(-25*time.Hour)) || v.Start.After(now.Add(5*time.Minute)) || v.First.Before(v.Start) || v.Last.After(v.Start.Add(time.Minute)) || v.Last.Before(v.First) || v.EvidenceAt.IsZero() || v.EvidenceAt.After(now.Add(5*time.Minute)) {
			return errInvalidBatch
		}
		for _, n := range []uint64{v.Connections, v.Blocked, v.Uploaded, v.Downloaded, v.FlowMilliseconds} {
			if n > math.MaxInt64 {
				return errInvalidBatch
			}
		}
	}
	return nil
}
func Ingest(ctx context.Context, pool *pgxpool.Pool, b activity.Batch, now time.Time) error {
	if err := Validate(b, now); err != nil {
		return err
	}
	data, _ := json.Marshal(b)
	hash := sha256.Sum256(data)
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	result, err := tx.Exec(ctx, `INSERT INTO relay_activity_receipts(batch_id,payload_hash) VALUES($1,$2) ON CONFLICT DO NOTHING`, b.ID, hash[:])
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		var previous []byte
		if err = tx.QueryRow(ctx, `SELECT payload_hash FROM relay_activity_receipts WHERE batch_id=$1`, b.ID).Scan(&previous); err != nil {
			return err
		}
		if string(previous) != string(hash[:]) {
			return errInvalidBatch
		}
		return tx.Commit(ctx)
	}
	for _, v := range b.Buckets {
		// Removal wins ingestion and future authentication; teacher ownership is joined at read time.
		result, err = tx.Exec(ctx, `INSERT INTO relay_activity(device_id,bucket_start,hostname,destination_ip,transport,decision,reason,first_seen,last_seen,connections,blocked,uploaded,downloaded,flow_milliseconds)
 SELECT id,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14 FROM devices WHERE id=$1 AND removed_at IS NULL AND platform='ios'
 ON CONFLICT(device_id,bucket_start,hostname,destination_ip,transport,decision,reason) DO UPDATE SET
 first_seen=LEAST(relay_activity.first_seen,EXCLUDED.first_seen),last_seen=GREATEST(relay_activity.last_seen,EXCLUDED.last_seen),
 connections=relay_activity.connections+EXCLUDED.connections,blocked=relay_activity.blocked+EXCLUDED.blocked,uploaded=relay_activity.uploaded+EXCLUDED.uploaded,downloaded=relay_activity.downloaded+EXCLUDED.downloaded,flow_milliseconds=relay_activity.flow_milliseconds+EXCLUDED.flow_milliseconds`, v.Device, v.Start, v.Hostname, v.IP, v.Transport, v.Decision, v.Reason, v.First, v.Last, int64(v.Connections), int64(v.Blocked), int64(v.Uploaded), int64(v.Downloaded), int64(v.FlowMilliseconds))
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			continue
		}
		// Persist only transitions, never raw flow histories. Evidence time does not advance for an idle socket.
		_, err = tx.Exec(ctx, `INSERT INTO device_blackbox_events(device_id,student_id,service,category,event_type,metadata)
 SELECT d.id,d.student_id,'relay','network','relay.authenticated',jsonb_build_object('status',$2::text)
 FROM devices d LEFT JOIN ios_relay_devices r ON r.device_id=d.id
 WHERE d.id=$1 AND (r.last_authenticated_at IS NULL OR (r.policy_state<>$2 AND r.last_authenticated_at<$3))`, v.Device, v.PolicyState, v.EvidenceAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO ios_relay_devices(device_id,last_authenticated_at,policy_state) VALUES($1,$2,$3)
 ON CONFLICT(device_id) DO UPDATE SET last_authenticated_at=GREATEST(ios_relay_devices.last_authenticated_at,EXCLUDED.last_authenticated_at),
 policy_state=CASE WHEN ios_relay_devices.last_authenticated_at IS NULL OR EXCLUDED.last_authenticated_at>ios_relay_devices.last_authenticated_at THEN EXCLUDED.policy_state ELSE ios_relay_devices.policy_state END`, v.Device, v.EvidenceAt, v.PolicyState)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Retain is chunked so maintenance never monopolizes the database.
func Retain(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, query := range []string{`DELETE FROM relay_activity WHERE ctid IN(SELECT ctid FROM relay_activity WHERE bucket_start<now()-interval '30 days' LIMIT 10000)`, `DELETE FROM relay_activity_receipts WHERE batch_id IN(SELECT batch_id FROM relay_activity_receipts WHERE created_at<now()-interval '7 days' LIMIT 10000)`} {
		for {
			result, err := pool.Exec(ctx, query)
			if err != nil {
				return err
			}
			if result.RowsAffected() < 10000 {
				break
			}
		}
	}
	return nil
}

func RunPolicy(ctx context.Context, pool *pgxpool.Pool, cache *policycache.Cache, state *statefile.Dir) {
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	previous := ""
	for {
		attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
		snapshot, err := policycache.Load(attempt, pool)
		cancel()
		if err != nil {
			cache.Failed()
		} else {
			now := time.Now()
			cache.Install(snapshot, now)
			if saveErr := statefile.Save(state, "policy", snapshot, now); saveErr != nil {
				slog.Warn("Relay policy snapshot not saved", "service", "relay", "event_type", "relay.state_save_failed")
			}
		}
		state := cache.State()
		if state != previous {
			slog.Warn("Relay policy state", "service", "relay", "event_type", "relay.policy_state", "status", state)
			previous = state
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
func RunTelemetry(ctx context.Context, pool *pgxpool.Pool, tracker *activity.Tracker) {
	maintenance := time.NewTicker(time.Hour)
	defer maintenance.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-maintenance.C:
			attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
			_ = Retain(attempt, pool)
			cancel()
		case batch := <-tracker.Queue:
			success := false
			for retry := 0; retry < 3; retry++ {
				attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
				err := Ingest(attempt, pool, batch, time.Now())
				cancel()
				if err == nil {
					success = true
					break
				}
				timer := time.NewTimer(time.Duration(1<<retry) * time.Second)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
			if !success {
				tracker.Dropped.Add(uint64(len(batch.Buckets)))
				slog.Warn("Relay telemetry dropped", "service", "relay", "event_type", "relay.telemetry_degraded", "count", len(batch.Buckets))
			}
		}
	}
}
