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
	var failed int
	if err := dbForContext(ctx).QueryRow(ctx, `SELECT count(*) FROM incident_deliveries WHERE delivered_at IS NULL AND last_error_code='provider_failure'`).Scan(&failed); err != nil {
		return err
	}
	_, err := ObserveIncident(ctx, IncidentObservation{Type: "fcm_delivery_failure", Component: "fcm", Key: "provider_failure", Healthy: failed == 0, Impacted: failed > 0, Details: map[string]any{"error_code": "provider_failure", "pending_deliveries": failed}})
	return err
}

type incidentPushSender func(context.Context, string, string, string, map[string]string, string) error

func dispatchIncidentPushes(ctx context.Context, send incidentPushSender) error {
	for n := 0; n < 50; n++ {
		found := false
		err := withDBTransaction(ctx, func(tx sqlExecutor) error {
			rows, err := tx.Query(ctx, `SELECT q.id,q.incident_id,q.user_id,q.audience,i.type,q.attempts
    FROM incident_deliveries q JOIN incidents i ON i.id=q.incident_id
    WHERE q.delivered_at IS NULL AND q.next_attempt_at<=now() ORDER BY q.id LIMIT 1 FOR UPDATE OF q SKIP LOCKED`)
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
			rows.Close()
			if err != nil || !found {
				return err
			}
			// Resolve token ownership immediately before delivery, including account
			// deactivation, role changes and student transfers since queue creation.
			tokens, err := tx.Query(ctx, `SELECT t.token FROM user_fcm_tokens t JOIN users u ON u.id=t.user_id
    WHERE u.id=$1 AND u.is_active AND (($2='dev' AND u.role='dev') OR
      ($2='teacher' AND u.role IN ('teacher','dev') AND EXISTS(SELECT 1 FROM incidents i JOIN users s ON s.id=i.student_id WHERE i.id=$3 AND s.created_by=u.id)))`, user, audience, id)
			if err != nil {
				return err
			}
			var values []string
			for tokens.Next() {
				var token string
				if err = tokens.Scan(&token); err != nil {
					tokens.Close()
					return err
				}
				values = append(values, token)
			}
			err = tokens.Err()
			tokens.Close()
			if err != nil {
				return err
			}
			allSent := len(values) > 0
			var errorCode *string
			for _, token := range values {
				sum := sha256.Sum256([]byte(token))
				hash := hex.EncodeToString(sum[:])
				var sent bool
				if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_delivery_tokens WHERE delivery_id=$1 AND token_hash=$2)`, delivery, hash).Scan(&sent); err != nil {
					return err
				}
				if sent {
					continue
				}
				path := "/alerts"
				var locale string
				if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT locale FROM incident_user_locales WHERE user_id=$1),'en')`, user).Scan(&locale); err != nil {
					return err
				}
				title, body := incidentPushText(locale, audience)
				if audience == "dev" {
					path = "/system-alerts"
				}
				sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				err = send(sendCtx, token, title, body, map[string]string{"recipient_user_id": user.String(), "incident_id": id.String(), "incident_type": kind, "url": path + "?incident=" + id.String()}, id.String())
				cancel()
				if err != nil {
					code := "provider_failure"
					errorCode = &code
					allSent = false
					continue
				}
				if _, err = tx.Exec(ctx, `INSERT INTO incident_delivery_tokens(delivery_id,token_hash) VALUES($1,$2) ON CONFLICT DO NOTHING`, delivery, hash); err != nil {
					return err
				}
			}
			delay := time.Duration(min(attempts+1, 60)) * time.Minute
			_, err = tx.Exec(ctx, `UPDATE incident_deliveries SET attempts=attempts+1,delivered_at=CASE WHEN $2 THEN now() ELSE NULL END,next_attempt_at=$3,last_error_code=$4 WHERE id=$1`, delivery, allSent, time.Now().Add(delay), errorCode)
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
