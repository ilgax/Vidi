package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The Relay guard removes Relay profiles from every iPad while the Relay
// service is unusable (down, no usable authorization, or unable to resolve
// names) and reinstalls them after it recovers. Strict Relay has no device-side
// fallback, so without this a broken Relay takes away all internet; DNS
// filtering stays on meanwhile. It cannot act when the whole server is down,
// since removal travels through this server's MDM.
const (
	relayGuardSettingKey = "ios_relay_guard"
	relayGuardIncident   = "relay_auto_suspended"
)

var (
	relayGuardInterval = 30 * time.Second
	relayGuardTrip     = 10 * time.Minute
	relayGuardRecover  = 10 * time.Minute
	relayMonitorURL    = envOr("RELAY_MONITOR_URL", "http://relay:8090")
	relayGuardClient   = &http.Client{Timeout: 3 * time.Second}
)

type relayGuardSetting struct {
	Suspended bool       `json:"suspended"`
	Since     *time.Time `json:"since,omitempty"`
}

// relayGuardSuspended is read inside device reconciliation, so a suspension
// applies to every enabled device the same way a disabled override does.
func relayGuardSuspended(ctx context.Context, exec sqlExecutor) (bool, error) {
	var data []byte
	err := exec.QueryRow(ctx, `SELECT value FROM system_settings WHERE key=$1`, relayGuardSettingKey).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var s relayGuardSetting
	if json.Unmarshal(data, &s) != nil {
		return false, errors.New("invalid relay guard state")
	}
	return s.Suspended, nil
}

// relayGuard applies hysteresis so a deploy restart or a short blip never
// removes profiles, and a flapping Relay is not reinstalled immediately.
type relayGuard struct {
	unhealthySince, healthySince time.Time
}

// step returns the new suspended state and whether it changed.
func (g *relayGuard) step(healthy, suspended bool, now time.Time) (bool, bool) {
	if healthy {
		g.unhealthySince = time.Time{}
		if g.healthySince.IsZero() {
			g.healthySince = now
		}
		if suspended && now.Sub(g.healthySince) >= relayGuardRecover {
			return false, true
		}
		return suspended, false
	}
	g.healthySince = time.Time{}
	if g.unhealthySince.IsZero() {
		g.unhealthySince = now
	}
	if !suspended && now.Sub(g.unhealthySince) >= relayGuardTrip {
		return true, true
	}
	return suspended, false
}

func relayServing(ctx context.Context) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, relayMonitorURL+"/servingz", nil)
	if err != nil {
		return false
	}
	response, err := relayGuardClient.Do(request)
	if err != nil {
		return false
	}
	_ = response.Body.Close()
	return response.StatusCode == http.StatusOK
}

func setRelayGuard(ctx context.Context, suspended bool, now time.Time) error {
	s := relayGuardSetting{Suspended: suspended}
	if suspended {
		s.Since = &now
	}
	data, _ := json.Marshal(s)
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		// Same exclusive lock as runtime changes: reconciles see one fleet state.
		if _, err := exec.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('relay-runtime',0))`); err != nil {
			return err
		}
		_, err := exec.Exec(ctx, `INSERT INTO system_settings(key,value) VALUES($1,$2::json) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=now()`, relayGuardSettingKey, string(data))
		return err
	})
}

func reconcileAllRelayDevices(ctx context.Context) {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT id FROM devices WHERE platform='ios' AND removed_at IS NULL ORDER BY id`)
	if err != nil {
		return
	}
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := reconcileRelayDevice(ctx, id); err != nil {
			slog.Warn("Relay reconciliation unavailable", "device_id", id, "event_type", "relay.reconcile_failed", "reason", relayFailureReason(err))
		}
	}
}

// StartRelayGuard runs only where Relay infrastructure is configured.
func StartRelayGuard(ctx context.Context) {
	go func() {
		guard := relayGuard{}
		ticker := time.NewTicker(relayGuardInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !relayInfrastructureReady() {
				continue
			}
			attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
			healthy := relayServing(attempt)
			suspended, err := relayGuardSuspended(attempt, dbForContext(attempt))
			if err != nil {
				cancel()
				continue
			}
			next, changed := guard.step(healthy, suspended, time.Now())
			if changed {
				if err := setRelayGuard(attempt, next, time.Now()); err != nil {
					cancel()
					continue
				}
				if next {
					slog.Error("Relay unusable; removing Relay profiles until it recovers", "event_type", "relay.auto_suspended")
				} else {
					slog.Info("Relay recovered; reinstalling Relay profiles", "event_type", "relay.auto_resumed")
				}
			}
			_, _ = ObserveIncident(attempt, IncidentObservation{Type: relayGuardIncident, Key: "relay", Component: "system", At: time.Now(), Healthy: !next, Impacted: next, Details: map[string]any{"status": map[bool]string{true: "suspended", false: "active"}[next]}})
			cancel()
			if changed {
				// Converge now rather than waiting for the minute reconciler scan.
				run, done := context.WithTimeout(ctx, 2*time.Minute)
				reconcileAllRelayDevices(run)
				done()
			}
		}
	}()
}
