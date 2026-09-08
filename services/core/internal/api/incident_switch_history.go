package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// UserSwitchInterval separates real device occurrence times from server observation.
type UserSwitchInterval struct {
	BackgroundAt time.Time `json:"background_at"`
	ReturnedAt   time.Time `json:"returned_at"`
	DurationMS   *int64    `json:"duration_ms"`
	ObservedAt   time.Time `json:"observed_at"`
}

// Project only explicitly queued post-cutover sources, never a heartbeat history scan.
// Source, incident and pending receipt updates are locked/committed together.
func projectCompletedUserSwitches(ctx context.Context, device *uuid.UUID) error {
	for n := 0; n < 100; n++ {
		found := false
		var published uuid.UUID
		err := withDBTransaction(ctx, func(tx sqlExecutor) error {
			candidate := device
			if candidate == nil {
				var next uuid.UUID
				err := tx.QueryRow(ctx, `SELECT p.device_id FROM incident_switch_projection p JOIN android_user_switch_events e USING(device_id,client_event_id)
                    WHERE p.pending AND e.returned_at IS NOT NULL ORDER BY p.updated_at,p.device_id,p.client_event_id LIMIT 1`).Scan(&next)
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				if err != nil {
					return err
				}
				candidate = &next
			}
			// Same lock order as source persistence: device first, projection second.
			// Otherwise incident FK key-share locks can deadlock with a concurrent report.
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))", *candidate); err != nil {
				return err
			}
			var d, student, event uuid.UUID
			var id *uuid.UUID
			var interval UserSwitchInterval
			err := tx.QueryRow(ctx, `SELECT p.device_id,d.student_id,p.client_event_id,p.incident_id,e.background_at,e.returned_at,e.duration_ms,e.last_reported_at
    FROM incident_switch_projection p JOIN android_user_switch_events e USING(device_id,client_event_id)
    JOIN devices d ON d.id=p.device_id WHERE p.pending AND e.returned_at IS NOT NULL AND p.device_id=$1
    ORDER BY p.updated_at,p.device_id,p.client_event_id LIMIT 1 FOR UPDATE OF p SKIP LOCKED`, *candidate).Scan(&d, &student, &event, &id, &interval.BackgroundAt, &interval.ReturnedAt, &interval.DurationMS, &interval.ObservedAt)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			if interval.ReturnedAt.Before(time.Now().Add(-userSwitchRetention)) {
				_, err = tx.Exec(ctx, `UPDATE incident_switch_projection SET pending=false WHERE device_id=$1 AND client_event_id=$2`, d, event)
				return err
			}
			raw, err := json.Marshal(map[string]any{"interval": interval})
			if err != nil {
				return err
			}
			if id == nil {
				created := uuid.New()
				id = &created
				_, err = tx.Exec(ctx, `INSERT INTO incidents(id,dedup_key,type,audience,component,student_id,device_id,teacher_severity,state,first_seen_at,last_seen_at,healthy_since,resolved_at,details)
    VALUES($1,$2,'android_user_switch','teacher','device',$3,$4,'info','resolved',$5,$6,$7,$7,$8)`, *id, "android_user_switch:interval:"+d.String()+":"+event.String(), student, d, interval.BackgroundAt, interval.ObservedAt, interval.ReturnedAt, raw)
				if err != nil {
					return err
				}
				if err = incidentEvent(ctx, tx, *id, interval.BackgroundAt, "detected", map[string]any{}, true); err != nil {
					return err
				}
				if err = incidentEvent(ctx, tx, *id, interval.ReturnedAt, "resolved", map[string]any{}, true); err != nil {
					return err
				}
				published = *id
			} else {
				tag, e := tx.Exec(ctx, `UPDATE incidents SET details=$2,version=version+1 WHERE id=$1 AND details IS DISTINCT FROM $2::jsonb`, *id, raw)
				if e != nil {
					return e
				}
				if tag.RowsAffected() > 0 {
					published = *id
				}
			}
			_, err = tx.Exec(ctx, `UPDATE incident_switch_projection SET pending=false,incident_id=$3 WHERE device_id=$1 AND client_event_id=$2`, d, event, *id)
			return err
		})
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
		if published != uuid.Nil {
			broadcastIncident(ctx, published)
		}
	}
	return nil
}
