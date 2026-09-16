package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"core/internal/fcm"

	"github.com/google/uuid"
)

func queueIncidentPush(ctx context.Context, tx sqlExecutor, i Incident, c IncidentType, reason string) error {
	if c.Audience != "teacher" {
		_, err := tx.Exec(ctx, `INSERT INTO incident_deliveries(incident_id,user_id,audience,reason,version)
   SELECT $1,id,'dev',$2,$3 FROM users WHERE role='dev' AND is_active ON CONFLICT DO NOTHING`, i.ID, reason, i.Version)
		if err != nil {
			return err
		}
	}
	if c.Push && i.Confirmed && !i.Suppressed && i.StudentID != nil && reason == "created" {
		_, err := tx.Exec(ctx, `INSERT INTO incident_deliveries(incident_id,user_id,audience,reason,version)
   SELECT $1,u.id,'teacher',$2,$3 FROM users s JOIN users u ON u.id=s.created_by
   WHERE s.id=$4 AND u.is_active AND u.role IN ('teacher','dev') ON CONFLICT DO NOTHING`, i.ID, reason, i.Version, *i.StudentID)
		return err
	}
	return nil
}

// DispatchIncidentPushes locks one delivery at a time across replicas. Successful
// token deliveries are persisted separately. Provider acceptance followed by a DB
// crash can still redeliver; stable FCM tags collapse that unavoidable window.
func DispatchIncidentPushes(ctx context.Context) error {
	if err := dispatchIncidentPushes(ctx, fcm.SendIncidentPush); err != nil {
		return err
	}
	return reconcileIncidentDeliveryFailures(ctx)
}

func reconcileIncidentDeliveryFailures(ctx context.Context) error {
	var transient, configuration, payload, unknown int
	if err := dbForContext(ctx).QueryRow(ctx, `SELECT count(*) FILTER(WHERE last_error_code='provider_transient'),
 count(*) FILTER(WHERE last_error_code='provider_configuration'),count(*) FILTER(WHERE last_error_code='provider_payload'),
 count(*) FILTER(WHERE last_error_code IN ('legacy_unclassified','provider_failure')) FROM incident_deliveries WHERE completed_at IS NULL`).Scan(&transient, &configuration, &payload, &unknown); err != nil {
		return err
	}
	failed := transient + configuration + payload
	_, err := ObserveIncident(ctx, IncidentObservation{Type: "fcm_delivery_failure", Component: "fcm", Key: "provider_failure", Healthy: failed == 0 && unknown == 0, Impacted: failed > 0,
		Details: map[string]any{"transient": transient, "configuration": configuration, "payload": payload, "awaiting_classification": unknown}})
	return err
}

type incidentPushSender func(context.Context, string, string, string, map[string]string, string) error

func dispatchIncidentPushes(ctx context.Context, send incidentPushSender) error {
	for n := 0; n < 50; n++ {
		found := false
		err := withDBTransaction(ctx, func(tx sqlExecutor) error {
			rows, err := tx.Query(ctx, `SELECT q.id,q.incident_id,q.user_id,q.audience,i.type,q.attempts FROM incident_deliveries q JOIN incidents i ON i.id=q.incident_id
    WHERE q.completed_at IS NULL AND q.next_attempt_at<=now() ORDER BY q.id LIMIT 1 FOR UPDATE OF q SKIP LOCKED`)
			if err != nil {
				return err
			}
			var delivery int64
			var id, user uuid.UUID
			var audience, kind string
			var attempts int
			if rows.Next() {
				found = true
				err = rows.Scan(&delivery, &id, &user, &audience, &kind, &attempts)
			}
			rowErr := rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if rowErr != nil {
				return rowErr
			}
			if !found {
				return nil
			}
			if kind == bootstrapProfileIncident {
				var removed bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incidents i JOIN devices d ON d.id=i.device_id WHERE i.id=$1 AND d.removed_at IS NOT NULL)`, id).Scan(&removed); err != nil {
					return err
				}
				if removed {
					_, err := tx.Exec(ctx, `UPDATE incident_deliveries SET completed_at=now() WHERE id=$1`, delivery)
					return err
				}
			}
			if audience == "teacher" {
				if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtextextended($1,0))", "vidi-teacher-ownership:"+user.String()); err != nil {
					return err
				}
			}
			// xmin identifies this exact registration version, including same-token refresh.
			tokens, err := tx.Query(ctx, `SELECT t.token,t.xmin::text FROM user_fcm_tokens t JOIN users u ON u.id=t.user_id
    WHERE u.id=$1 AND u.is_active AND (($2='dev' AND u.role='dev') OR
    ($2='teacher' AND u.role IN ('teacher','dev') AND EXISTS(SELECT 1 FROM incidents i JOIN users s ON s.id=i.student_id WHERE i.id=$3 AND s.created_by=u.id)))`, user, audience, id)
			if err != nil {
				return err
			}
			type target struct{ token, version string }
			var targets []target
			for tokens.Next() {
				var t target
				if err = tokens.Scan(&t.token, &t.version); err != nil {
					tokens.Close()
					return err
				}
				targets = append(targets, t)
			}
			err = tokens.Err()
			tokens.Close()
			if err != nil {
				return err
			}
			retry := false
			var errorCode *string
			for _, target := range targets {
				sum := sha256.Sum256([]byte(target.token))
				hash := hex.EncodeToString(sum[:])
				var sent, rejected, current bool
				if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_delivery_tokens WHERE delivery_id=$1 AND token_hash=$2),
     EXISTS(SELECT 1 FROM incident_delivery_rejections WHERE delivery_id=$1 AND token_hash=$2 AND registration_version=$3)`, delivery, hash, target.version).Scan(&sent, &rejected); err != nil {
					return err
				}
				if sent || rejected {
					continue
				}
				if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_fcm_tokens t JOIN users u ON u.id=t.user_id WHERE t.token=$1 AND t.user_id=$2 AND t.xmin::text=$3 AND u.is_active
     AND (($4='dev' AND u.role='dev') OR ($4='teacher' AND u.role IN ('teacher','dev') AND EXISTS(SELECT 1 FROM incidents i JOIN users s ON s.id=i.student_id WHERE i.id=$5 AND s.created_by=u.id))))`, target.token, user, target.version, audience, id).Scan(&current); err != nil {
					return err
				}
				if !current {
					retry = true
					continue
				}
				path := "/alerts"
				if audience == "dev" {
					path = "/system-alerts"
				}
				var locale string
				if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT locale FROM incident_user_locales WHERE user_id=$1),'en')`, user).Scan(&locale); err != nil {
					return err
				}
				title, body := incidentPushText(locale, audience)
				if kind == iosComplianceIncident && audience == "teacher" {
					title, body = remediationPushText(locale)
				}
				if kind == bootstrapProfileIncident && audience == "teacher" {
					title = "Vidi enrollment profile changed"
					body = "Vidi detected a change to the expected enrollment profile on this device. Manual review or re-enrollment may be required."
					if locale == "tr" {
						title = "Vidi kayıt profili değişti"
						body = "Vidi bu cihazın beklenen kayıt profilinde bir değişiklik algıladı. Elle inceleme veya yeniden kayıt gerekebilir."
					}
				}
				url := path + "?incident=" + id.String()
				if kind == "app_access_request" {
					title, body, url, err = accessPushText(ctx, tx, id, locale)
					if err != nil {
						return err
					}
				}
				sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				sendErr := send(sendCtx, target.token, title, body, map[string]string{"recipient_user_id": user.String(), "incident_id": id.String(), "incident_type": kind, "url": url}, id.String())
				cancel()
				if sendErr != nil {
					code := fcm.ClassifyIncidentSendError(sendErr)
					if code == fcm.IncidentTokenRejected {
						// Never delete a registration changed while the network send was in flight.
						tag, e := tx.Exec(ctx, `DELETE FROM user_fcm_tokens WHERE token=$1 AND user_id=$2 AND xmin::text=$3`, target.token, user, target.version)
						if e != nil {
							return e
						}
						if tag.RowsAffected() == 0 {
							retry = true
						}
						if _, e = tx.Exec(ctx, `INSERT INTO incident_delivery_rejections(delivery_id,token_hash,registration_version) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, delivery, hash, target.version); e != nil {
							return e
						}
					} else {
						retry = true
						errorCode = &code
					}
					continue
				}
				if _, err = tx.Exec(ctx, `INSERT INTO incident_delivery_tokens(delivery_id,token_hash) VALUES($1,$2) ON CONFLICT DO NOTHING`, delivery, hash); err != nil {
					return err
				}
			}
			outcome := "pending"
			if !retry {
				var delivered, rejected bool
				if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_delivery_tokens WHERE delivery_id=$1),EXISTS(SELECT 1 FROM incident_delivery_rejections WHERE delivery_id=$1)`, delivery).Scan(&delivered, &rejected); err != nil {
					return err
				}
				switch {
				case delivered:
					outcome = "delivered"
				case rejected:
					outcome = "undeliverable"
				default:
					outcome = "no_recipient"
				}
			}
			delay := time.Duration(min(attempts+1, 60)) * time.Minute
			_, err = tx.Exec(ctx, `UPDATE incident_deliveries SET attempts=attempts+1,outcome=$2,
    delivered_at=CASE WHEN $2='delivered' THEN COALESCE(delivered_at,now()) ELSE delivered_at END,
    completed_at=CASE WHEN $2<>'pending' THEN now() END,next_attempt_at=$3,last_error_code=$4 WHERE id=$1`, delivery, outcome, time.Now().Add(delay), errorCode)
			return err
		})
		if err != nil {
			return fmt.Errorf("dispatch incident delivery: %w", err)
		}
		if !found {
			return nil
		}
	}
	return nil
}

func broadcastIncident(ctx context.Context, id uuid.UUID) {
	if pending, ok := ctx.Value(incidentNotificationsKey{}).(map[uuid.UUID]bool); ok {
		pending[id] = true
		return
	}
	rows, err := dbForContext(ctx).Query(ctx, `SELECT DISTINCT u.id FROM users u WHERE u.is_active AND (
  (u.role='dev' AND EXISTS(SELECT 1 FROM incidents WHERE id=$1 AND audience IN ('dev','both'))) OR
  (u.role IN ('teacher','dev') AND EXISTS(SELECT 1 FROM incidents i WHERE i.id=$1 AND i.audience IN ('teacher','both') AND
   (EXISTS(SELECT 1 FROM users s WHERE s.id=i.student_id AND s.created_by=u.id) OR
    EXISTS(SELECT 1 FROM incident_affected a JOIN users s ON s.id=a.student_id WHERE a.incident_id=i.id AND s.created_by=u.id)))))`, id)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var user uuid.UUID
		if rows.Scan(&user) == nil {
			GlobalHub.Broadcast(user.String(), MustMarshal(map[string]any{"type": "incident_updated", "data": map[string]any{"id": id}}))
		}
	}
}
