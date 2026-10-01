package api

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"core/internal/db"
)

const iosLockReassertDelay = 5 * time.Second

// iosLockIntentEnded marks a DeviceLock retired because its desired lock ended
// (unlock, expiry, replacement, unenrollment). It is cancellation, not an MDM
// pipeline failure, so incident evidence excludes it.
const iosLockIntentEnded = "lock_intent_ended"

// The public lock child and history retention share one preference: the first
// device acknowledgement of a revision is stable evidence, otherwise the newest
// attempt. Later repetitions therefore never change the teacher projection.
const iosLockEvidenceOrder = `(state='acknowledged') DESC,CASE WHEN state='acknowledged' THEN created_at END ASC,created_at DESC,command_uuid DESC`

// The existing command ledger is the durable schedule. An unresolved command
// owns its revision until a device result completes it; APNs never completes it.
// These predicates are shared by preparation, transport and final OS handoff.
const iosLockCurrentSQL = `d.platform='ios' AND d.removed_at IS NULL AND u.is_active
 AND d.udid=c.enrollment_id AND o.kind='lock' AND o.desired_locked
 AND o.lock_revision=c.desired_revision AND d.lock_revision=c.desired_revision
 AND d.locked_until>clock_timestamp()
 AND d.ios_enrollment_generation=o.enrollment_generation
 AND d.enrolled_at IS NOT DISTINCT FROM o.enrolled_at`

func iosLockRetryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 4 {
		return 5 * time.Minute
	}
	return 30 * time.Second * time.Duration(1<<(attempts-1))
}

func prepareIOSLockCommand(ctx context.Context, device uuid.UUID) (uuid.UUID, error) {
	var command uuid.UUID
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		// Device row locking serializes competing reconcilers with each other and
		// with teacher updates. Re-read intent here, never trust the fleet scan.
		var enrollment, message string
		var revision int64
		err := tx.QueryRow(ctx, `SELECT d.udid,COALESCE(d.lock_message,''),d.lock_revision
 FROM devices d JOIN users u ON u.id=d.student_id
 JOIN device_operations o ON o.device_id=d.id AND o.kind='lock' AND o.lock_revision=d.lock_revision
 WHERE d.id=$1 AND d.platform='ios' AND d.removed_at IS NULL AND u.is_active
 AND d.locked_until>clock_timestamp() AND o.desired_locked
 AND d.ios_enrollment_generation=o.enrollment_generation AND d.enrolled_at IS NOT DISTINCT FROM o.enrolled_at
 FOR UPDATE OF d`, device).Scan(&enrollment, &message, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var previous uuid.UUID
		var state string
		var due bool
		err = tx.QueryRow(ctx, `SELECT command_uuid,state,COALESCE(completed_at<=clock_timestamp()-
 CASE WHEN state='acknowledged' THEN make_interval(secs=>$4) ELSE interval '5 minutes' END,false) FROM mdm_commands
 WHERE device_id=$1 AND purpose='ios:DeviceLock' AND desired_revision=$2 AND enrollment_id=$3
 ORDER BY (state IN ('queued','pending','not_now')) DESC,created_at DESC,command_uuid DESC LIMIT 1`, device, revision, enrollment, iosLockReassertDelay.Seconds()).Scan(&previous, &state, &due)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			if pendingCommandStates[state] {
				command = previous // Recover the same UUID, including after a crash.
				return nil
			}
			if !due {
				return nil
			}
		}
		command = uuid.New()
		nested := context.WithValue(ctx, lockOperationRevisionKey{}, revision)
		_, err = insertQueuedCommandWithExecutor(nested, tx, device, enrollment, command,
			replaceCommandUUID(DeviceLockCommandPlist(message, ""), command.String()), CommandPurposeDeviceLock, "")
		if err != nil {
			return err
		}
		// Successful repetitions are deliberately private children of the one
		// teacher operation. Retain a bounded diagnostic window, not an endless
		// command archive. Never delete unresolved or the latest command, nor the
		// evidence command of any revision whose lock operation is still retained.
		_, err = tx.Exec(ctx, `DELETE FROM mdm_commands WHERE command_uuid IN (
 SELECT command_uuid FROM mdm_commands WHERE device_id=$1 AND purpose='ios:DeviceLock'
 AND state IN ('acknowledged','failed') ORDER BY created_at DESC,command_uuid DESC OFFSET 16)
 AND command_uuid NOT IN (SELECT DISTINCT ON (desired_revision) command_uuid FROM mdm_commands c
 WHERE device_id=$1 AND purpose='ios:DeviceLock' AND state IN ('acknowledged','failed')
 AND EXISTS(SELECT 1 FROM device_operations o WHERE o.device_id=$1 AND o.kind='lock' AND o.lock_revision=c.desired_revision)
 ORDER BY desired_revision,`+iosLockEvidenceOrder+`)`, device)
		return err
	})
	return command, err
}

func dispatchIOSLockCommand(ctx context.Context, command uuid.UUID) error {
	claim := uuid.New()
	var device, teacher uuid.UUID
	var enrollment, body string
	var attempts int
	err := dbForContext(ctx).QueryRow(ctx, `UPDATE mdm_commands c SET
 read_dispatch_lease_until=clock_timestamp()+interval '30 seconds',read_dispatch_claim=$2
 FROM devices d,users u,device_operations o
 WHERE c.command_uuid=$1 AND c.device_id=d.id AND u.id=d.student_id AND o.device_id=d.id
 AND c.purpose='ios:DeviceLock' AND c.state IN ('queued','pending','not_now') AND `+iosLockCurrentSQL+`
 AND c.read_dispatch_after<=clock_timestamp() AND (c.read_dispatch_lease_until IS NULL OR c.read_dispatch_lease_until<clock_timestamp())
 RETURNING c.device_id,u.created_by,c.enrollment_id,c.plist,c.read_dispatch_attempts`, command, claim).Scan(&device, &teacher, &enrollment, &body, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = dbForContext(ctx).Exec(cleanup, `UPDATE mdm_commands SET read_dispatch_lease_until=NULL,
 read_dispatch_after=clock_timestamp()+make_interval(secs=>$3),read_dispatch_attempts=LEAST(read_dispatch_attempts+1,100)
 WHERE command_uuid=$1 AND read_dispatch_claim=$2`, command, claim, iosLockRetryDelay(attempts+1).Seconds())
	}()
	protected := ctx
	if teacherFromCtx(ctx).ID != teacher {
		var release func()
		protected, release, err = acquireTeacherOwnership(ctx, teacher)
		if err != nil {
			return err
		}
		defer release()
	}
	return withDBTransaction(protected, func(tx sqlExecutor) error {
		var current uuid.UUID
		err := tx.QueryRow(protected, `SELECT d.id FROM mdm_commands c
 JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=d.student_id
 JOIN device_operations o ON o.device_id=d.id AND o.lock_revision=c.desired_revision
 WHERE c.command_uuid=$1 AND c.purpose='ios:DeviceLock' AND c.state IN ('queued','pending','not_now')
 AND c.read_dispatch_claim=$2 AND c.read_dispatch_lease_until>clock_timestamp() AND u.created_by=$3 AND `+iosLockCurrentSQL+`
 FOR SHARE OF d,u`, command, claim, teacher).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if db.NanoMDMPool == nil {
			return fmt.Errorf("lock delivery storage unavailable")
		}
		// Retire obsolete queue entries before the new revision's APNs wakeup.
		// Their previous offline backoff must not block a replacement lock at
		// NanoMDM's queue head. The current device/student locks fence transport
		// while exact old UUIDs are cancelled; unrelated commands are untouched.
		nested := withDBPool(protected, incidentTxDB{tx})
		if err = retireObsoleteIOSLockQueue(nested, device); err != nil {
			return err
		}
		var active bool
		var result, status *string
		err = db.NanoMDMPool.QueryRow(protected, `SELECT active,status,result FROM vidi_device_operation_queue WHERE id=$1 AND command_uuid=$2`, enrollment, command.String()).Scan(&active, &status, &result)
		if err == nil {
			if result != nil && status != nil && *status != "NotNow" {
				payload, _ := json.Marshal(map[string]any{"topic": "mdm.Connect", "acknowledge_event": map[string]any{
					"command_uuid": command.String(), "status": *status, "raw_payload": base64.StdEncoding.EncodeToString([]byte(*result)), "enrollment_id": enrollment}})
				return handleAcknowledge(protected, payload, enrollment)
			}
			if active {
				// Re-push the existing queue entry at bounded backoff. Offline or
				// APNs failure never allocates another command/UUID.
				_, err = nudgeComplianceCommand(protected, enrollment)
				return err
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// Hold intent/ownership row locks through enqueue; a delayed transport
		// cannot race past an already committed unlock/replacement.
		_, err = nanoEnqueueRaw(protected, enrollment, []byte(body))
		return err // Even a rejected transport retries the same durable row.
	})
}

func retireObsoleteIOSLockQueue(ctx context.Context, device uuid.UUID) error {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT c.command_uuid,c.enrollment_id FROM mdm_commands c
 WHERE c.device_id=$1 AND c.purpose='ios:DeviceLock' AND NOT EXISTS(
 SELECT 1 FROM devices d JOIN users u ON u.id=d.student_id
 JOIN device_operations o ON o.device_id=d.id AND o.lock_revision=c.desired_revision
 WHERE d.id=c.device_id AND `+iosLockCurrentSQL+`)`, device)
	if err != nil {
		return err
	}
	type obsolete struct {
		command    uuid.UUID
		enrollment string
	}
	var commands []obsolete
	for rows.Next() {
		var c obsolete
		if err = rows.Scan(&c.command, &c.enrollment); err != nil {
			rows.Close()
			return err
		}
		commands = append(commands, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range commands {
		if _, err = db.NanoMDMPool.Exec(ctx, `SELECT vidi_cancel_lock_command($1,$2)`, c.enrollment, c.command.String()); err != nil {
			return err
		}
		if err = markCommandFailed(ctx, c.command, iosLockIntentEnded); err != nil {
			return err
		}
	}
	return nil
}

func reconcileIOSLocks(ctx context.Context) error {
	if err := retireStaleIOSLocks(ctx); err != nil {
		return err
	}
	rows, err := dbForContext(ctx).Query(ctx, `SELECT d.id FROM devices d JOIN users u ON u.id=d.student_id
 JOIN device_operations o ON o.device_id=d.id AND o.kind='lock' AND o.lock_revision=d.lock_revision
 LEFT JOIN LATERAL (SELECT state,completed_at,read_dispatch_after,read_dispatch_lease_until FROM mdm_commands
 WHERE device_id=d.id AND purpose='ios:DeviceLock' AND desired_revision=d.lock_revision AND enrollment_id=d.udid ORDER BY (state IN ('queued','pending','not_now')) DESC,created_at DESC,command_uuid DESC LIMIT 1) c ON true
 WHERE d.platform='ios' AND d.removed_at IS NULL AND u.is_active AND d.locked_until>clock_timestamp()
 AND o.desired_locked AND d.ios_enrollment_generation=o.enrollment_generation AND d.enrolled_at IS NOT DISTINCT FROM o.enrolled_at
 AND (c.state IS NULL OR c.state='acknowledged' AND c.completed_at<=clock_timestamp()-interval '5 seconds'
 OR c.state='failed' AND c.completed_at<=clock_timestamp()-interval '5 minutes'
 OR c.state IN ('queued','pending','not_now') AND c.read_dispatch_after<=clock_timestamp()
 AND (c.read_dispatch_lease_until IS NULL OR c.read_dispatch_lease_until<clock_timestamp()))
 ORDER BY COALESCE(c.read_dispatch_after,c.completed_at,o.accepted_at),d.id LIMIT 100`)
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
	// Bound fleet concurrency so a slow/offline transport does not monopolize
	// the successful ACK cadence of every other device. Per-command claims and
	// per-device row locking still own deduplication across all server workers.
	var group sync.WaitGroup
	slots := make(chan struct{}, iosLockWorkers())
dispatch:
	for _, device := range devices {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			break dispatch
		}
		group.Add(1)
		SafeGo(func() {
			defer group.Done()
			defer func() { <-slots }()
			attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			command, err := prepareIOSLockCommand(attempt, device)
			if err == nil && command != uuid.Nil {
				err = dispatchIOSLockCommand(attempt, command)
			}
			if err != nil {
				slog.Warn("iOS Secure Lock reconciliation deferred", "device_id", device, "err", err)
			}
		})
	}
	group.Wait()
	return ctx.Err()
}

// Each attempt can hold a pooled connection across NanoMDM enqueue/APNs, and
// every final handoff holds another. Keep the fleet scan to a quarter of Core's
// pool (at most eight) so lock reassertion never starves API requests.
func iosLockWorkers() int {
	workers := 8
	if pool, ok := db.Pool.(*db.ScopedPool); ok && pool.Pool != nil {
		workers = min(workers, max(1, int(pool.Config().MaxConns)/4))
	}
	return workers
}

func retireStaleIOSLocks(ctx context.Context) error {
	if db.NanoMDMPool == nil {
		return nil // Final delivery authorization still fails closed.
	}
	rows, err := dbForContext(ctx).Query(ctx, `UPDATE mdm_commands c SET
 read_dispatch_lease_until=clock_timestamp()+interval '30 seconds',read_dispatch_claim=gen_random_uuid(),
 read_dispatch_after=clock_timestamp()+interval '5 minutes'
 WHERE c.command_uuid IN (SELECT c.command_uuid FROM mdm_commands c
 WHERE c.purpose='ios:DeviceLock' AND c.state IN ('queued','pending','not_now')
 AND c.read_dispatch_after<=clock_timestamp() AND (c.read_dispatch_lease_until IS NULL OR c.read_dispatch_lease_until<clock_timestamp())
 AND NOT EXISTS(SELECT 1 FROM devices d JOIN users u ON u.id=d.student_id
 JOIN device_operations o ON o.device_id=d.id AND o.lock_revision=c.desired_revision
 WHERE d.id=c.device_id AND `+iosLockCurrentSQL+`)
 ORDER BY c.created_at LIMIT 100 FOR UPDATE OF c SKIP LOCKED)
 RETURNING c.command_uuid,c.enrollment_id`)
	if err != nil {
		return err
	}
	type stale struct {
		command    uuid.UUID
		enrollment string
	}
	var commands []stale
	for rows.Next() {
		var c stale
		if err = rows.Scan(&c.command, &c.enrollment); err != nil {
			rows.Close()
			return err
		}
		commands = append(commands, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range commands {
		if _, err = db.NanoMDMPool.Exec(ctx, `SELECT vidi_cancel_lock_command($1,$2)`, c.enrollment, c.command.String()); err != nil {
			return err
		}
		if err = markCommandFailed(ctx, c.command, iosLockIntentEnded); err != nil {
			return err
		}
	}
	return nil
}

func startIOSLockEnforcement(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	SafeGo(func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
			if err := reconcileIOSLocks(attempt); err != nil && ctx.Err() == nil {
				slog.Warn("iOS Secure Lock reconciliation unavailable", "err", err)
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	return done
}

// NanoMDM holds this response open through the device response write. The row
// locks keep unlock/replacement/unenrollment/ownership changes from committing
// between authorization and handoff. Disconnect or the short deadline releases
// the transaction; no in-memory enforcement schedule is involved.
func HandleIOSLockDelivery(w http.ResponseWriter, r *http.Request) {
	user, key, ok := r.BasicAuth()
	if !ok || user != "nanomdm" || nanomdmWebhookKey == "" || subtle.ConstantTimeCompare([]byte(key), []byte(nanomdmWebhookKey)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var request struct {
		Command    uuid.UUID `json:"command_uuid"`
		Enrollment string    `json:"enrollment_id"`
	}
	limitBody(w, r, 2048)
	if decodeSingleJSON(r, &request) != nil || request.Command == uuid.Nil || request.Enrollment == "" {
		http.Error(w, "invalid command", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	written := false
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		var validFor int64
		var student uuid.UUID
		// Ownership/lifecycle writers lock students before their devices. Follow
		// that order here rather than deadlocking a transfer halfway through
		// authorization. The final query rechecks the same student and intent.
		err := tx.QueryRow(ctx, `SELECT u.id FROM mdm_commands c
 JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=d.student_id
 WHERE c.command_uuid=$1 AND c.enrollment_id=$2 AND c.purpose='ios:DeviceLock'
 FOR SHARE OF u`, request.Command, request.Enrollment).Scan(&student)
		if err == nil {
			// The permit is a duration measured on the database clock, so a
			// NanoMDM host with a skewed wall clock cannot misjudge its expiry.
			err = tx.QueryRow(ctx, `SELECT GREATEST(0,floor(EXTRACT(EPOCH FROM LEAST(d.locked_until,clock_timestamp()+interval '8 seconds')-clock_timestamp())*1000))::bigint
 FROM mdm_commands c JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=d.student_id
 JOIN device_operations o ON o.device_id=d.id AND o.lock_revision=c.desired_revision
 WHERE c.command_uuid=$1 AND c.enrollment_id=$2 AND d.student_id=$3 AND c.purpose='ios:DeviceLock'
 AND c.request_type='DeviceLock' AND c.state IN ('queued','pending','not_now') AND `+iosLockCurrentSQL+`
 FOR SHARE OF d,c`, request.Command, request.Enrollment, student).Scan(&validFor)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			// Retire a stale NanoMDM queue head on the very check-in that
			// discovers it. A replacement lock need not wait for the retired
			// command's offline retry backoff before becoming reachable. If the
			// cancellation cannot be applied, fail visibly rather than answering
			// an empty response that leaves the stale head blocking the queue.
			if db.NanoMDMPool == nil {
				return fmt.Errorf("lock delivery storage unavailable")
			}
			if _, err = db.NanoMDMPool.Exec(ctx, `SELECT vidi_cancel_lock_command($1,$2)`, request.Enrollment, request.Command.String()); err != nil {
				slog.Error("iOS Secure Lock stale handoff cancellation failed", "command_uuid", request.Command, "err", err)
				return err
			}
			// Unrevisioned or superseded Core rows end with the queue entry.
			if _, err = tx.Exec(ctx, `UPDATE mdm_commands SET state='failed',error_message=$3,completed_at=now()
 WHERE command_uuid=$1 AND enrollment_id=$2 AND purpose='ios:DeviceLock' AND state IN ('queued','pending','not_now')`,
				request.Command, request.Enrollment, iosLockIntentEnded); err != nil {
				return err
			}
			w.WriteHeader(http.StatusGone)
			written = true
			return nil
		}
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		written = true
		if err = json.NewEncoder(w).Encode(map[string]any{"valid_for_ms": validFor}); err != nil {
			return err
		}
		if err = http.NewResponseController(w).Flush(); err != nil {
			return err
		}
		timer := time.NewTimer(time.Duration(validFor) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		return nil
	})
	if err != nil && !written {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
	}
}
