package api

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// One acceptance receipt covers the existing aggregate action. Savepoints keep
// its existing partial-result semantics; no transport runs inside the transaction.
// The receipt stores counts only, never a roster or per-device inventory.
func handleIdempotentOverviewUsage(w http.ResponseWriter, r *http.Request) {
	key, err := uuid.Parse(r.Header.Get("Idempotency-Key"))
	if err != nil || key == uuid.Nil {
		http.Error(w, "invalid idempotency key", 400)
		return
	}
	teacher := teacherFromCtx(r.Context())
	actor, role := auditActor(teacher)
	digest := sha256.Sum256([]byte("overview_collection"))
	var deliveries []overviewUsageDelivery
	var requested, pending, failed int
	err = withDBTransaction(r.Context(), func(tx sqlExecutor) error {
		ctx := r.Context()
		lock := actor.String() + ":" + role + ":" + teacher.ID.String() + ":" + teacher.Role + ":" + key.String()
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lock); err != nil {
			return err
		}
		var kind string
		err := tx.QueryRow(ctx, `SELECT kind,requested_count,pending_count,failed_count FROM device_operation_receipts WHERE actor_id=$1 AND actor_role=$2 AND effective_id=$3 AND effective_role=$4 AND client_request_id=$5 AND expires_at>now()`, actor, role, teacher.ID, teacher.Role, key).Scan(&kind, &requested, &pending, &failed)
		if err == nil {
			if kind != "overview_collection" {
				return errOperationIntentConflict
			}
			return nil
		}
		if !isNoRows(err) {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT d.id"+overviewUsageDevices+" ORDER BY d.id", teacher.ID)
		if err != nil {
			return err
		}
		var devices []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			devices = append(devices, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		nested := withDBPool(ctx, incidentTxDB{tx})
		at := time.Now().UTC()
		for _, device := range devices {
			if _, err = tx.Exec(ctx, `SAVEPOINT overview_device`); err != nil {
				return err
			}
			delivery, waiting, prepareErr := prepareOverviewUsageRefresh(nested, teacher.ID, device, at)
			if prepareErr != nil {
				failed++
				if _, err = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT overview_device`); err != nil {
					return err
				}
			} else {
				if waiting {
					pending++
				}
				if delivery != nil {
					requested++
					deliveries = append(deliveries, *delivery)
				}
			}
			if _, err = tx.Exec(ctx, `RELEASE SAVEPOINT overview_device`); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO device_operation_receipts(actor_id,effective_id,actor_role,effective_role,client_request_id,kind,intent_digest,enrollment_context,response_status,requested_count,pending_count,failed_count) VALUES($1,$2,$3,$4,$5,'overview_collection',$6,'workspace',202,$7,$8,$9) ON CONFLICT(actor_id,effective_id,actor_role,effective_role,client_request_id) DO UPDATE SET device_id=NULL,operation_id=NULL,kind=EXCLUDED.kind,intent_digest=EXCLUDED.intent_digest,enrollment_context=EXCLUDED.enrollment_context,response_status=202,requested_count=EXCLUDED.requested_count,pending_count=EXCLUDED.pending_count,failed_count=EXCLUDED.failed_count,created_at=now(),expires_at=now()+interval '24 hours' WHERE device_operation_receipts.expires_at<=now()`, actor, teacher.ID, role, teacher.Role, key, digest[:], requested, pending, failed)
		return err
	})
	if err != nil {
		code := 503
		if errors.Is(err, errOperationIntentConflict) {
			code = 409
		}
		http.Error(w, "usage refresh unavailable", code)
		return
	}
	if len(deliveries) > 0 {
		go deliverOverviewUsageRefreshes(deliveries)
	}
	writeJSONMeta(w, 202, map[string]int{"requested": requested, "pending": pending, "failed": failed}, map[string]any{"client_request_id": key, "server_time": time.Now().UTC()})
}
