package api

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

const runnerMaintenanceMissing = "runner_maintenance_missing"
const runnerHeartbeatGrace = 45 * time.Minute

var runnerHostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func expectedRunnerHosts(raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 64 {
		return nil, fmt.Errorf("too many expected runner hosts")
	}
	seen := make(map[string]bool, len(parts))
	for _, name := range parts {
		valid := runnerHostnamePattern.MatchString(name) && strings.TrimSpace(name) == name && !seen[name]
		for _, label := range strings.Split(name, ".") {
			valid = valid && runnerHostLabel.MatchString(label)
		}
		if !valid {
			return nil, fmt.Errorf("invalid expected runner host configuration")
		}
		seen[name] = true
	}
	return parts, nil
}

func ReconcileRunnerMaintenanceMissing(ctx context.Context) error {
	if !incidentsActive.Load() {
		return nil
	}
	hosts, err := expectedRunnerHosts(os.Getenv("RUNNER_HEALTH_EXPECTED_HOSTS"))
	if err != nil {
		return err
	}
	return reconcileRunnerMaintenanceMissing(ctx, hosts, time.Now().UTC())
}

func reconcileRunnerMaintenanceMissing(ctx context.Context, hosts []string, now time.Time) error {
	return incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7242092525)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE runner_health_expectations SET expected=false WHERE expected=true AND NOT (host_name=ANY($1::text[]))`, hosts); err != nil {
			return err
		}
		for _, name := range hosts {
			if _, err := tx.Exec(ctx, `INSERT INTO runner_health_expectations(host_name,expected_since,expected)
 VALUES($1,$2,true) ON CONFLICT(host_name) DO UPDATE SET
 expected_since=CASE WHEN runner_health_expectations.expected THEN runner_health_expectations.expected_since ELSE excluded.expected_since END,
 expected=true`, name, now); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT host_name,expected_since,last_received_at,expected FROM runner_health_expectations`)
		if err != nil {
			return err
		}
		type state struct {
			name     string
			since    time.Time
			received *time.Time
			expected bool
		}
		states := []state{}
		for rows.Next() {
			var s state
			if err = rows.Scan(&s.name, &s.since, &s.received, &s.expected); err != nil {
				rows.Close()
				return err
			}
			states = append(states, s)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, s := range states {
			reference := s.since
			if s.received != nil && s.received.After(reference) {
				reference = *s.received
			}
			missing := s.expected && now.Sub(reference) > runnerHeartbeatGrace
			if _, err = ObserveIncident(ctx, IncidentObservation{Type: runnerMaintenanceMissing,
				Key: s.name, At: now, Healthy: !missing,
				Details: map[string]any{"host_name": s.name, "expected_since": s.since,
					"last_received_at": s.received, "grace_seconds": 2700}}); err != nil {
				return err
			}
		}
		return nil
	})
}
