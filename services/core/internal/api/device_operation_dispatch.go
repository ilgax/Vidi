package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"core/internal/db"
)

func recoverableReadCommand(purpose string) bool {
	return purpose == CommandPurposeInstalledAppList || purpose == CommandPurposeDeviceInformation || purpose == CommandPurposeProfileList
}

// The existing profile/inventory reconciler owns these retries. A bounded lease
// is committed before transport; a NanoMDM durable queue/result lookup precedes
// every same-UUID retry. Relay and remediation keep their specialized owners.
func dispatchTrackedReadCommand(ctx context.Context, command uuid.UUID) error {
	var device, teacher uuid.UUID
	var enrollment, body string
	var attempts int
	claim := uuid.New()
	err := dbForContext(ctx).QueryRow(ctx, `UPDATE mdm_commands c SET read_dispatch_lease_until=now()+interval '30 seconds',read_dispatch_claim=$2
  FROM device_operations o,devices d,users u WHERE c.command_uuid=$1 AND (o.mdm_command_id=c.command_uuid OR o.kind='lock' AND o.device_id=c.device_id AND o.lock_revision=c.desired_revision) AND d.id=c.device_id AND u.id=d.student_id
  AND c.purpose IN ('ios:InstalledAppList','ios:DeviceInformation','ios:ProfileList','ios:DeviceLock') AND c.state IN ('queued','pending','not_now')
  AND (c.read_dispatch_lease_until IS NULL OR c.read_dispatch_lease_until<now()) AND c.read_dispatch_after<=now()
  AND (o.kind<>'lock' OR o.lock_revision=d.lock_revision AND d.locked_until>now()) AND d.removed_at IS NULL AND d.ios_enrollment_generation=o.enrollment_generation AND d.udid=c.enrollment_id AND u.is_active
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
		_, _ = dbForContext(ctx).Exec(cleanup, `UPDATE mdm_commands SET read_dispatch_lease_until=NULL,read_dispatch_after=now()+interval '30 seconds' WHERE command_uuid=$1 AND read_dispatch_claim=$2`, command, claim)
	}()
	protected := ctx
	if teacherFromCtx(ctx).ID == uuid.Nil {
		var release func()
		protected, release, err = acquireTeacherOwnership(ctx, teacher)
		if err != nil {
			return err
		}
		defer release()
	}
	var current bool
	err = dbForContext(protected).QueryRow(protected, `SELECT EXISTS(SELECT 1 FROM mdm_commands c JOIN device_operations o ON (o.mdm_command_id=c.command_uuid OR o.kind='lock' AND o.device_id=c.device_id AND o.lock_revision=c.desired_revision) JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=d.student_id WHERE c.command_uuid=$1 AND c.read_dispatch_claim=$3 AND c.read_dispatch_lease_until>now() AND c.state IN ('queued','pending','not_now') AND (o.kind<>'lock' OR o.lock_revision=d.lock_revision AND d.locked_until>now()) AND d.removed_at IS NULL AND d.ios_enrollment_generation=o.enrollment_generation AND d.udid=c.enrollment_id AND u.created_by=$2 AND u.is_active)`, command, teacher, claim).Scan(&current)
	if err != nil {
		return err
	}
	if !current {
		return nil
	}
	if db.NanoMDMPool == nil {
		return fmt.Errorf("inventory delivery storage unavailable")
	}
	var active bool
	var result, status *string
	err = db.NanoMDMPool.QueryRow(protected, `SELECT active,status,result FROM vidi_device_operation_queue WHERE id=$1 AND command_uuid=$2`, enrollment, command.String()).Scan(&active, &status, &result)
	if err == nil {
		if result != nil && status != nil && *status != "NotNow" {
			id := command.String()
			payload, _ := json.Marshal(map[string]any{"topic": "mdm.Connect", "acknowledge_event": map[string]any{"command_uuid": id, "status": *status, "raw_payload": base64.StdEncoding.EncodeToString([]byte(*result)), "enrollment_id": enrollment}})
			return handleAcknowledge(protected, payload, enrollment)
		}
		// Existing accepted work stays in the OS queue; do not re-enqueue or push it.
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if attempts >= 20 {
		return fmt.Errorf("inventory dispatch retry budget exhausted")
	}
	if _, err = dbForContext(protected).Exec(protected, `UPDATE mdm_commands SET read_dispatch_attempts=read_dispatch_attempts+1 WHERE command_uuid=$1 AND read_dispatch_claim=$2`, command, claim); err != nil {
		return err
	}
	_, err = nanoEnqueueRaw(protected, enrollment, []byte(body))
	if err != nil && !errors.Is(err, errTransientNanoEnqueue) {
		return markCommandFailed(protected, command, "enqueue_rejected")
	}
	return err // Transport uncertainty never becomes a definitive device failure.
}

func reconcileTrackedReadCommands(ctx context.Context) error {
	// Minimal receipts expire independently of source retention. Each existing
	// worker tick removes at most 500; competing workers skip each other's rows.
	if _, err := dbForContext(ctx).Exec(ctx, `DELETE FROM device_operation_receipts WHERE ctid IN (SELECT ctid FROM device_operation_receipts WHERE expires_at<=now() ORDER BY expires_at LIMIT 500 FOR UPDATE SKIP LOCKED)`); err != nil {
		return err
	}

	rows, err := dbForContext(ctx).Query(ctx, `SELECT c.command_uuid FROM mdm_commands c JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=d.student_id WHERE d.removed_at IS NULL AND u.is_active AND EXISTS(SELECT 1 FROM device_operations o WHERE o.device_id=d.id AND o.enrollment_generation=d.ios_enrollment_generation AND (o.mdm_command_id=c.command_uuid OR o.kind='lock' AND o.lock_revision=c.desired_revision AND o.lock_revision=d.lock_revision AND d.locked_until>now())) AND d.udid=c.enrollment_id AND purpose IN ('ios:InstalledAppList','ios:DeviceInformation','ios:ProfileList','ios:DeviceLock') AND state IN ('queued','pending','not_now') AND read_dispatch_after<=now() AND (read_dispatch_lease_until IS NULL OR read_dispatch_lease_until<now()) ORDER BY read_dispatch_after,created_at LIMIT 10`)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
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
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = dispatchTrackedReadCommand(ctx, id)
	}
	return nil
}
