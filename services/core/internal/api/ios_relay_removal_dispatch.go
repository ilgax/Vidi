package api

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"core/internal/db"
	"core/internal/relayconfig"
)

// Relay's existing reconciler owns removal retries too. Session advisory locks
// retain its runtime/revision ordering, while the claim commits before network
// I/O. InstallProfile continues through the encrypted Relay dispatcher.
func dispatchRelayRemovals(ctx context.Context, device uuid.UUID) error {
	pool, ok := dbForContext(ctx).(*db.ScopedPool)
	if !ok {
		return nil
	} // SQL doubles do not model the production connection lease.
	var pending bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mdm_commands WHERE device_id=$1 AND purpose='ios:RelayProfile' AND request_type='RemoveProfile' AND state IN ('queued','pending','not_now'))`, device).Scan(&pending); err != nil {
		return err
	}
	if !pending {
		return nil
	}
	var teacher uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT u.created_by FROM devices d JOIN users u ON u.id=d.student_id WHERE d.id=$1 AND u.is_active AND d.removed_at IS NULL`, device).Scan(&teacher); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	protected := ctx
	if teacherFromCtx(ctx).ID == uuid.Nil {
		var release func()
		var err error
		protected, release, err = acquireTeacherOwnership(ctx, teacher)
		if err != nil {
			return err
		}
		defer release()
	}
	conn, err := pool.Acquire(protected)
	if err != nil {
		return err
	}
	gate := "relay:" + device.String()
	_, err = conn.Exec(protected, `SELECT pg_advisory_lock_shared(hashtextextended('relay-runtime',0)),pg_advisory_lock(hashtextextended($1,0))`, gate)
	if err != nil {
		_ = conn.Hijack().Close(context.Background())
		return err
	}
	// Always clean this particular lease, including cancellation at acquisition.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var unlocked bool
		err := conn.QueryRow(cleanup, `SELECT pg_advisory_unlock(hashtextextended($1,0)) AND pg_advisory_unlock_shared(hashtextextended('relay-runtime',0))`, gate).Scan(&unlocked)
		if err != nil || !unlocked {
			_ = conn.Hijack().Close(cleanup)
		} else {
			conn.Release()
		}
	}()
	protected = db.BindConnection(protected, conn)
	claim := uuid.New()
	var command uuid.UUID
	var enrollment, revision string
	err = conn.QueryRow(protected, `UPDATE mdm_commands c SET read_dispatch_lease_until=now()+interval '30 seconds',read_dispatch_claim=$2
 FROM devices d,users u WHERE c.command_uuid=(SELECT command_uuid FROM mdm_commands WHERE device_id=$1 AND purpose='ios:RelayProfile' AND request_type='RemoveProfile' AND state IN ('queued','pending','not_now') AND read_dispatch_after<=now() AND (read_dispatch_lease_until IS NULL OR read_dispatch_lease_until<now()) ORDER BY created_at LIMIT 1)
 AND d.id=c.device_id AND u.id=d.student_id AND u.created_by=$3 AND u.is_active AND d.removed_at IS NULL AND d.udid=c.enrollment_id AND c.profile_generation=d.ios_enrollment_generation
 RETURNING c.command_uuid,c.enrollment_id,c.relay_desired_hash`, device, claim, teacher).Scan(&command, &enrollment, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(protected), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(cleanup, `UPDATE mdm_commands SET read_dispatch_lease_until=NULL,read_dispatch_after=now()+interval '30 seconds' WHERE command_uuid=$1 AND read_dispatch_claim=$2`, command, claim)
	}()
	status, err := loadRelayStatus(protected, pool, device)
	if err != nil {
		return err
	}
	if status.Desired.Mode == relayconfig.Unknown {
		return nil
	}
	absent := status.Desired.Mode == relayconfig.DisabledMode || status.Desired.Mode == relayconfig.FleetDisabled || status.Desired.Mode == relayconfig.Unsupported
	if !absent || status.Enrollment != enrollment || (revision != "" && status.Revision != revision) {
		return markCommandFailed(protected, command, "profile_superseded")
	}
	if db.NanoMDMPool == nil {
		return errors.New("relay removal delivery storage unavailable")
	}
	var result *string
	var active bool
	err = db.NanoMDMPool.QueryRow(protected, `SELECT active,status FROM vidi_device_operation_queue WHERE id=$1 AND command_uuid=$2`, enrollment, command.String()).Scan(&active, &result)
	if err == nil {
		if result != nil && *result != "NotNow" {
			state := CommandStateFailed
			if *result == "Acknowledged" {
				state = CommandStateAcked
			}
			return updateCommandState(protected, command, state, "")
		}
		return nil // Accepted work stays in the OS queue, including NotNow.
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	tag, err := conn.Exec(protected, `UPDATE mdm_commands SET read_dispatch_attempts=read_dispatch_attempts+1 WHERE command_uuid=$1 AND read_dispatch_claim=$2 AND read_dispatch_lease_until>now() AND read_dispatch_attempts<20`, command, claim)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return nil
	}
	// Reconstruct only this trusted removal; never resend arbitrary stored plists.
	body := replaceCommandUUID(RemoveProfileCommandPlist(relayconfig.Identifier), command.String())
	_, err = nanoEnqueueRaw(protected, enrollment, body)
	if err != nil && !errors.Is(err, errTransientNanoEnqueue) {
		return markCommandFailed(protected, command, "enqueue_rejected")
	}
	return err
}
