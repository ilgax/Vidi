package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// acceptDeviceOperation participates in the existing domain transaction. There
// is no generic dispatcher or mutable operation lifecycle here. The callback
// contains persistence only; wakeups/delivery remain after its commit.
func acceptDeviceOperation(r *http.Request, device uuid.UUID, kind string, intent any,
	status *int, create func(sqlExecutor) error, source func() uuid.UUID,
	replay func(sqlExecutor, uuid.UUID) error) (string, error) {
	column := map[string]string{"screen_time": "screen_time_id", "vpn_recovery": "vpn_recovery_id", "dns_retry": "dns_retry_id", "ios_inventory": "mdm_command_id", "ios_status": "mdm_command_id", "ios_profile_repair": "mdm_command_id", "lock": "lock_source_id"}[kind]
	if column == "" {
		return "", fmt.Errorf("unsupported source family")
	}
	rawKey := r.Header.Get("Idempotency-Key")
	if rawKey == "" {
		return "", withDBTransaction(r.Context(), create)
	}
	var key uuid.UUID
	var err error
	if rawKey != "" {
		key, err = uuid.Parse(rawKey)
		if err != nil || key == uuid.Nil {
			return "", errOperationKeyInvalid
		}
	}
	encoded, err := json.Marshal(intent)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	t := teacherFromCtx(r.Context())
	actor, actorRole := auditActor(t)
	operation := ""
	err = withDBTransaction(r.Context(), func(tx sqlExecutor) error {
		ctx := r.Context()
		var enrollment string
		lock := actor.String() + ":" + actorRole + ":" + t.ID.String() + ":" + t.Role + ":" + key.String()
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lock); err != nil {
			return err
		}
		if kind == "ios_profile_repair" {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('relay-runtime',0)),pg_advisory_xact_lock(hashtextextended($1,0)),pg_advisory_xact_lock_shared(hashtextextended('ios-profile-repair-runtime',0))`, "relay:"+device.String()); err != nil {
				return err
			}
		}
		// The domain device lock also fences reenrollment during acceptance.
		if err := tx.QueryRow(ctx, `SELECT COALESCE(ios_enrollment_generation::text,enrolled_at::text) FROM devices WHERE id=$1 AND removed_at IS NULL FOR UPDATE`, device).Scan(&enrollment); err != nil {
			return err
		}
		if rawKey != "" {
			var oldDigest []byte
			var oldDevice *uuid.UUID
			var oldKind, oldEnrollment string
			var sourceID uuid.UUID
			err := tx.QueryRow(ctx, `SELECT COALESCE(x.operation_id,''),x.intent_digest,x.device_id,x.kind,x.enrollment_context,x.response_status,COALESCE(o.`+column+`,'00000000-0000-0000-0000-000000000000'::uuid)
    FROM device_operation_receipts x LEFT JOIN device_operations o ON o.operation_id=x.operation_id
    WHERE actor_id=$1 AND effective_id=$2 AND actor_role=$3 AND effective_role=$4 AND client_request_id=$5 AND expires_at>now()`, actor, t.ID, actorRole, t.Role, key).Scan(&operation, &oldDigest, &oldDevice, &oldKind, &oldEnrollment, status, &sourceID)
			if err == nil {
				if oldDevice == nil || *oldDevice != device || oldKind != kind || oldEnrollment != enrollment || !bytes.Equal(oldDigest, digest[:]) {
					return errOperationIntentConflict
				}
				return replay(tx, sourceID)
			}
			if !isNoRows(err) {
				return err
			}
		}
		if err := create(tx); err != nil {
			return err
		}
		if *status < 200 || *status >= 300 {
			return nil
		}
		if source() != uuid.Nil {
			if err := tx.QueryRow(ctx, `SELECT operation_id FROM device_operations WHERE `+column+`=$1`, source()).Scan(&operation); err != nil {
				return err
			}
		}
		if rawKey != "" {
			// Reusing an expired key is an explicit new action at the server boundary;
			// dashboard recovery never silently resubmits one after receipt expiry.
			_, err := tx.Exec(ctx, `INSERT INTO device_operation_receipts(actor_id,effective_id,actor_role,effective_role,client_request_id,device_id,kind,intent_digest,enrollment_context,operation_id,response_status)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11)
    ON CONFLICT(actor_id,effective_id,actor_role,effective_role,client_request_id) DO UPDATE SET device_id=EXCLUDED.device_id,kind=EXCLUDED.kind,intent_digest=EXCLUDED.intent_digest,enrollment_context=EXCLUDED.enrollment_context,operation_id=EXCLUDED.operation_id,response_status=EXCLUDED.response_status,created_at=now(),expires_at=now()+interval '24 hours' WHERE device_operation_receipts.expires_at<=now()`, actor, t.ID, actorRole, t.Role, key, device, kind, digest[:], enrollment, operation, *status)
			return err
		}
		return nil
	})
	return operation, err
}

func operationMetadata(id string) map[string]any {
	// The ID survives even if a post-commit status read is unavailable. Clients
	// reconcile it through the authorized compact resource; no command is retried.
	meta := map[string]any{"server_time": time.Now().UTC()}
	if id != "" {
		meta["operation"] = map[string]any{"operation_id": id}
	}
	return meta
}

// Used only while an existing family persists accepted intent. Reconciliation
// retains its own dispatcher after commit.
type operationAcceptanceKey struct{}

// Persist an allowlisted teacher read command using existing purpose deduplication.
func acceptTeacherReadCommand(ctx context.Context, tx sqlExecutor, device uuid.UUID, enrollment, purpose string, body []byte, retireStale bool) (uuid.UUID, error) {
	nested := withDBPool(ctx, incidentTxDB{tx})
	if retireStale {
		if _, err := tx.Exec(ctx, `UPDATE mdm_commands SET state='failed',completed_at=now(),error_message='stale ProfileList superseded by manual refresh' WHERE device_id=$1 AND purpose=$2 AND state=ANY($3::text[]) AND created_at<=now()-interval '15 minutes'`, device, purpose, cmdPendingStates()); err != nil {
			return uuid.Nil, err
		}
	}
	command := uuid.New()
	_, err := insertQueuedCommandIfNoPending(nested, device, enrollment, command, replaceCommandUUID(body, command.String()), purpose, "")
	if errors.Is(err, errCommandDuplicatePending) {
		err = tx.QueryRow(ctx, `SELECT command_uuid FROM mdm_commands WHERE device_id=$1 AND purpose=$2 AND state=ANY($3::text[]) ORDER BY created_at DESC LIMIT 1`, device, purpose, cmdPendingStates()).Scan(&command)
	}
	return command, err
}
