package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const operationsHealthFile = "/app/operations-health/current.json"
const operationsHealthLimit = 262144
const operationsHealthSource = "operations-health:snapshot"

type operationsHealthReport struct {
	Format    int                    `json:"format"`
	Generated float64                `json:"generated_at"`
	Hosts     []operationsHealthHost `json:"hosts"`
}
type operationsHealthHost struct {
	ID     string                  `json:"id"`
	Role   string                  `json:"role"`
	Checks []operationsHealthCheck `json:"checks"`
}
type operationsHealthCheck struct {
	Kind     string   `json:"kind"`
	Key      string   `json:"key"`
	Status   string   `json:"status"`
	Observed *float64 `json:"observed_at"`
	Percent  *float64 `json:"percent"`
}

func operationsHostIncident(kind string) bool {
	return oneOf(kind, "host_capacity_pressure", "host_service_failed", "host_timer_failed", "host_worker_stale")
}

func operationsTime(seconds float64) time.Time {
	return time.UnixMicro(int64(seconds * 1e6)).UTC()
}

func validOperationsTime(seconds float64) bool {
	return !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds > 0 && seconds < 1e10
}

func (r operationsHealthReport) valid(now time.Time) bool {
	if r.Format != 1 || !validOperationsTime(r.Generated) || r.Hosts == nil || len(r.Hosts) > 64 {
		return false
	}
	at := operationsTime(r.Generated)
	if at.After(now) || now.Sub(at) > 120*time.Second {
		return false
	}
	hosts := map[string]bool{}
	for _, host := range r.Hosts {
		id, err := uuid.Parse(host.ID)
		if err != nil || id == uuid.Nil || id.String() != host.ID || hosts[host.ID] || !oneOf(host.Role, "production", "verifier") {
			return false
		}
		hosts[host.ID] = true
		expected := map[string]bool{}
		for _, key := range []string{"disk", "inodes", "memory", "swap", "cpu"} {
			expected["capacity:"+key] = true
		}
		for _, key := range []string{"heartbeat", "observations"} {
			expected["worker:"+key] = true
		}
		if host.Role == "production" {
			for _, key := range []string{"admin", "core", "dns", "mdm", "proxy", "postgres", "relay"} {
				expected["service:"+key] = true
			}
			for _, key := range []string{"vidi-backup.timer", "vidi-backup-request.timer", "vidi-backup-watchdog.timer"} {
				expected["timer:"+key] = true
			}
		} else {
			expected["timer:vidi-backup-verify.timer"] = true
		}
		if len(host.Checks) != len(expected) {
			return false
		}
		for _, check := range host.Checks {
			key := check.Kind + ":" + check.Key
			if !expected[key] || !oneOf(check.Status, "healthy", "failure", "unavailable") {
				return false
			}
			delete(expected, key)
			if check.Observed != nil && !validOperationsTime(*check.Observed) {
				return false
			}
			if check.Status != "unavailable" && (check.Observed == nil || *check.Observed > r.Generated || r.Generated-*check.Observed > 120) {
				return false
			}
			if check.Percent != nil && (check.Kind != "capacity" || math.IsNaN(*check.Percent) || math.IsInf(*check.Percent, 0) || *check.Percent < 0 || *check.Percent > 100) {
				return false
			}
			if check.Kind == "capacity" && check.Status != "unavailable" {
				if check.Percent == nil {
					return false
				}
				threshold := 90.0
				if check.Key == "swap" {
					threshold = 80
				}
				if (*check.Percent >= threshold) != (check.Status == "failure") {
					return false
				}
			}
		}
	}
	return true
}

// Read only the fixed, bounded file in the executor's read-only directory mount.
// Names, arbitrary diagnostics, credentials and caller-selected incident policy
// are absent from this schema. Duplicate JSON keys are rejected before decoding.
func readOperationsHealth(path string, now time.Time) (*operationsHealthReport, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > operationsHealthLimit {
		return nil, fmt.Errorf("invalid operations health file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("operations health file changed")
	}
	raw, err := io.ReadAll(io.LimitReader(f, operationsHealthLimit+1))
	if err != nil || len(raw) > operationsHealthLimit {
		return nil, fmt.Errorf("operations health file unavailable")
	}
	unique := json.NewDecoder(bytes.NewReader(raw))
	if err = operationsJSONValue(unique); err != nil {
		return nil, err
	}
	if _, err = unique.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing operations health data")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var report operationsHealthReport
	if err = decoder.Decode(&report); err != nil || !report.valid(now) {
		return nil, fmt.Errorf("invalid operations health evidence")
	}
	return &report, nil
}

func operationsJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') && token != json.Delim('[') {
		return nil
	}
	keys := map[string]bool{}
	for decoder.More() {
		if token == json.Delim('{') {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || keys[name] {
				return fmt.Errorf("duplicate operations health field")
			}
			keys[name] = true
		}
		if err := operationsJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

func ReconcileOperationsHealthIncidents(ctx context.Context) error {
	if !incidentsActive.Load() {
		return nil
	}
	now := time.Now().UTC()
	report, _ := readOperationsHealth(operationsHealthFile, now)
	return reconcileOperationsHealth(ctx, report, now)
}

func reconcileOperationsHealth(ctx context.Context, report *operationsHealthReport, now time.Time) error {
	if report != nil && !report.valid(now) {
		return fmt.Errorf("invalid operations health evidence")
	}
	return incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7242090947)`); err != nil {
			return err
		}
		var previous time.Time
		err := tx.QueryRow(ctx, `SELECT observed_at FROM incident_observation_receipts WHERE source_key=$1`, operationsHealthSource).Scan(&previous)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if report == nil && previous.IsZero() {
			return nil
		} // Optional until first successful registration/report.
		if report != nil && !operationsTime(report.Generated).After(previous) {
			return nil
		}
		watermarks := map[string]time.Time{}
		receipts, err := tx.Query(ctx, `SELECT source_key,observed_at FROM incident_observation_receipts WHERE source_key LIKE 'operations-health:check:%'`)
		if err != nil {
			return err
		}
		for receipts.Next() {
			var key string
			var at time.Time
			if err = receipts.Scan(&key, &at); err != nil {
				receipts.Close()
				return err
			}
			watermarks[key] = at
		}
		err = receipts.Err()
		receipts.Close()
		if err != nil {
			return err
		}
		var sourceKeys []string
		var sourceTimes []time.Time
		rows, err := tx.Query(ctx, `SELECT type,details FROM incidents WHERE type=ANY($1::text[]) AND resolved_at IS NULL ORDER BY dedup_key`, []string{"host_capacity_pressure", "host_service_failed", "host_timer_failed", "host_worker_stale"})
		if err != nil {
			return err
		}
		type liveCheck struct {
			kind    string
			details map[string]any
		}
		live := []liveCheck{}
		liveKeys := map[string]bool{}
		for rows.Next() {
			var item liveCheck
			var raw []byte
			if err = rows.Scan(&item.kind, &raw); err == nil {
				err = json.Unmarshal(raw, &item.details)
			}
			if err != nil {
				rows.Close()
				return err
			}
			live = append(live, item)
			host, _ := item.details["host_id"].(string)
			signal, _ := item.details["signal"].(string)
			liveKeys[item.kind+":"+host+":"+signal] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		active := map[string]bool{}
		if report != nil {
			for _, host := range report.Hosts {
				active[host.ID] = true
				for _, check := range host.Checks {
					kind := map[string]string{"capacity": "host_capacity_pressure", "service": "host_service_failed", "timer": "host_timer_failed", "worker": "host_worker_stale"}[check.Kind]
					at := operationsTime(report.Generated)
					var observed *time.Time
					if check.Observed != nil {
						value := operationsTime(*check.Observed)
						observed = &value
					}
					source := "operations-health:check:" + host.ID + ":" + check.Kind + ":" + check.Key
					if check.Status != "unavailable" && observed != nil {
						if !observed.After(watermarks[source]) {
							continue
						}
						sourceKeys = append(sourceKeys, source)
						sourceTimes = append(sourceTimes, *observed)
					}
					// Healthy/unknown initial samples need a watermark, not an
					// incident row or a per-signal lifecycle transaction.
					if check.Status != "failure" && !liveKeys[kind+":"+host.ID+":"+check.Key] {
						continue
					}
					_, err = ObserveIncident(ctx, IncidentObservation{Type: kind, Key: host.ID + ":" + check.Key, Component: "operations", At: at, EvidenceAt: observed, Healthy: check.Status == "healthy", Unavailable: check.Status == "unavailable", Details: map[string]any{"host_id": host.ID, "host_role": host.Role, "signal": check.Key, "status": check.Status, "observed_at": observed, "percent": check.Percent}})
					if err != nil {
						return err
					}
				}
			}
		}
		for _, item := range live {
			host, _ := item.details["host_id"].(string)
			signal, _ := item.details["signal"].(string)
			if active[host] {
				continue
			}
			observation := IncidentObservation{Type: item.kind, Key: host + ":" + signal, Component: "operations", At: now, Unavailable: report == nil, Healthy: report != nil, Details: item.details}
			if report != nil {
				observation.ResolutionReason = "monitoring_ended"
				observation.Details["monitoring_ended"] = true
			} else {
				observation.Details["status"] = "unavailable"
			}
			if _, err = ObserveIncident(ctx, observation); err != nil {
				return err
			}
		}
		// A broken bridge is actionable, but does not prove that the host is down.
		if _, err = ObserveIncident(ctx, IncidentObservation{Type: "operations_health_unavailable", Key: "management", Component: "operations", At: now, Healthy: report != nil, Details: map[string]any{"status": map[bool]string{true: "healthy", false: "unavailable"}[report != nil]}}); err != nil {
			return err
		}
		if report != nil {
			if len(sourceKeys) > 0 {
				if _, err = tx.Exec(ctx, `INSERT INTO incident_observation_receipts(source_key,observed_at) SELECT unnest($1::text[]),unnest($2::timestamptz[]) ON CONFLICT(source_key) DO UPDATE SET observed_at=excluded.observed_at`, sourceKeys, sourceTimes); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `INSERT INTO incident_observation_receipts(source_key,observed_at) VALUES($1,$2) ON CONFLICT(source_key) DO UPDATE SET observed_at=excluded.observed_at`, operationsHealthSource, operationsTime(report.Generated))
		}
		return err
	})
}
