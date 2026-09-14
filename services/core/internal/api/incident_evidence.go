package api

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/google/uuid"
)

const incidentEvidenceTTL = 5 * time.Minute

func incidentEvidenceFresh(now, observed time.Time) bool {
	return !observed.After(now) && now.Sub(observed) < incidentEvidenceTTL
}

func incidentEvidenceTime(details json.RawMessage) *time.Time {
	var saved struct {
		ObservedAt *time.Time `json:"evidence_observed_at"`
	}
	_ = json.Unmarshal(details, &saved)
	return saved.ObservedAt
}

func sameIncidentID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Correlation changes the clock as well as presentation, in the parent's
// transaction. A dormant child is rearmed only by its next applicable check.
func rootOfflineIncidentChildren(ctx context.Context, tx sqlExecutor, root Incident, at time.Time, changed *[]uuid.UUID) error {
	if root.DeviceID == nil || root.HealthySince != nil || root.ResolvedAt != nil {
		return nil
	}
	var kinds []string
	for kind, c := range incidentCatalog {
		if c.offlineDependent() {
			kinds = append(kinds, kind)
		}
	}
	rows, err := tx.Query(ctx, `UPDATE incidents SET root_id=$1,monitored_since=NULL,healthy_since=NULL,teacher_severity='info',requires_attention=false,suppressed=true,suppression_reason='device_offline',state='detected',version=version+1 WHERE device_id=$2 AND type=ANY($3::text[]) AND resolved_at IS NULL AND (root_id IS DISTINCT FROM $1 OR monitored_since IS NOT NULL OR healthy_since IS NOT NULL OR NOT suppressed) RETURNING id`, root.ID, *root.DeviceID, kinds)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := incidentEvent(ctx, tx, id, at, "correlation_changed", map[string]any{}, true); err != nil {
			return err
		}
	}
	*changed = append(*changed, ids...)
	return nil
}

func expireDeviceIncidentEvidence(ctx context.Context, device, student uuid.UUID, now time.Time) error {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT type,details FROM incidents WHERE device_id=$1 AND resolved_at IS NULL`, device)
	if err != nil {
		return err
	}
	var expired []string
	for rows.Next() {
		var kind string
		var details json.RawMessage
		if err := rows.Scan(&kind, &details); err != nil {
			rows.Close()
			return err
		}
		if incidentCatalog[kind].EvidenceClass != EvidenceFresh {
			continue
		}
		at := incidentEvidenceTime(details)
		if at == nil || !incidentEvidenceFresh(now, *at) {
			expired = append(expired, kind)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, kind := range expired {
		if _, err := ObserveIncident(ctx, IncidentObservation{Type: kind, DeviceID: &device, StudentID: &student, At: now, Unavailable: true, Reevaluate: true}); err != nil {
			return err
		}
	}
	return nil
}

type incidentSchedule struct {
	days       []int32
	start, end time.Time
	location   *time.Location
}

// Count the union of applicable schedule intervals, including overnight windows
// and DST boundaries. No schedule means continuous monitoring. Unlike a worker
// tick counter, this survives restarts without charging unmonitored hours.
func incidentMonitoredDuration(ctx context.Context, student uuid.UUID, from, to time.Time, evidence ...*[]map[string]any) (time.Duration, error) {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT days_of_week,date '2000-01-01'+start_time,date '2000-01-01'+end_time,timezone FROM schedules WHERE student_id=$1`, student)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var schedules []incidentSchedule
	for rows.Next() {
		var s incidentSchedule
		var zone string
		if err := rows.Scan(&s.days, &s.start, &s.end, &zone); err != nil {
			return 0, err
		}
		s.location, err = time.LoadLocation(zone)
		if err != nil {
			s.location = time.UTC
		}
		schedules = append(schedules, s)
		if len(evidence) > 0 {
			*evidence[0] = append(*evidence[0], map[string]any{"days_of_week": s.days, "start_time": s.start.Format("15:04:05"), "end_time": s.end.Format("15:04:05"), "timezone": zone, "effective_timezone": s.location.String()})
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return monitoredIncidentDuration(schedules, from, to), nil
}

func monitoredIncidentDuration(schedules []incidentSchedule, from, to time.Time) time.Duration {
	if !to.After(from) {
		return 0
	}
	if len(schedules) == 0 {
		return to.Sub(from)
	}
	type interval struct{ start, end time.Time }
	var windows []interval
	for _, s := range schedules {
		local := from.In(s.location)
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, s.location).AddDate(0, 0, -1)
		for ; day.Before(to); day = day.AddDate(0, 0, 1) {
			if !scheduleIncludesDay(s.days, day.Weekday()) {
				continue
			}
			sh, sm, ss := s.start.Clock()
			eh, em, es := s.end.Clock()
			start := time.Date(day.Year(), day.Month(), day.Day(), sh, sm, ss, 0, s.location)
			endDay := day
			if clockSeconds(s.start) > clockSeconds(s.end) {
				endDay = day.AddDate(0, 0, 1)
			}
			end := time.Date(endDay.Year(), endDay.Month(), endDay.Day(), eh, em, es, 0, s.location)
			if start.Before(from) {
				start = from
			}
			if end.After(to) {
				end = to
			}
			if end.After(start) {
				windows = append(windows, interval{start, end})
			}
		}
	}
	sort.Slice(windows, func(i, j int) bool { return windows[i].start.Before(windows[j].start) })
	var elapsed time.Duration
	until := from
	for _, w := range windows {
		if w.start.Before(until) {
			w.start = until
		}
		if w.end.After(w.start) {
			elapsed += w.end.Sub(w.start)
			until = w.end
		}
	}
	return elapsed
}
