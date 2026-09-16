package api

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"core/internal/db"
	"core/internal/relayconfig"
	"core/relaysecure"
)

// Durable encrypted outbox. Locks serialize enqueue against runtime changes.
// Ambiguous HTTP responses retain the UUID; retries check NanoMDM before enqueue.
func dispatchRelayDevice(ctx context.Context, id uuid.UUID) error {
	var refreshEnrollment string
	err := withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('relay-runtime',0)),pg_advisory_xact_lock(hashtextextended($1,0))`, "relay:"+id.String()); err != nil {
			return err
		}
		rows, err := exec.Query(ctx, `SELECT command_uuid,enrollment_id,plist,relay_desired_hash,created_at FROM mdm_commands WHERE device_id=$1 AND purpose=$2 AND request_type='InstallProfile' AND state IN ('queued','pending','not_now') ORDER BY created_at LIMIT 10`, id, relayPurpose)
		if err != nil {
			return err
		}
		type work struct {
			id                         uuid.UUID
			enrollment, body, revision string
			created                    time.Time
		}
		var pending []work
		for rows.Next() {
			var w work
			if err = rows.Scan(&w.id, &w.enrollment, &w.body, &w.revision, &w.created); err != nil {
				rows.Close()
				return err
			}
			pending = append(pending, w)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(pending) == 0 {
			return nil
		}
		if db.NanoMDMPool == nil {
			return errors.New("relay encrypted NanoMDM storage unavailable")
		}
		status, err := loadRelayStatus(ctx, exec, id)
		if err != nil {
			return err
		}
		if _, err = exec.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('ios-profile-repair-runtime',0))`); err != nil {
			return err
		}
		repairEnabled, err := profileRepairRuntime(ctx, exec, id)
		if err != nil {
			return err
		}
		for _, w := range pending {
			var active bool
			var result *string
			err = db.NanoMDMPool.QueryRow(ctx, `SELECT active,status FROM vidi_relay_queue WHERE id=$1 AND command_uuid=$2`, w.enrollment, w.id.String()).Scan(&active, &result)
			exists := err == nil
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return errors.New("relay storage contract unavailable")
			}
			desired := status.Desired.Mode == relayconfig.Strict || status.Desired.Mode == relayconfig.Weaker
			obsolete := !repairEnabled || !desired || status.Enrollment != w.enrollment || status.Revision != w.revision || time.Since(w.created) > 24*time.Hour
			state := ""
			if result != nil && *result != "NotNow" {
				if *result == "Acknowledged" {
					state = CommandStateAcked
				} else {
					state = CommandStateFailed
				}
			}
			// A verified terminal ACK wins over dispatch age/runtime changes. The
			// activation trigger still fences by the current identity UUID.
			if state == "" && (obsolete || (exists && !active)) {
				var canceled bool
				if e := db.NanoMDMPool.QueryRow(ctx, `SELECT vidi_cancel_relay_command($1,$2)`, w.enrollment, w.id.String()).Scan(&canceled); e != nil {
					return errors.New("relay command cancellation unavailable")
				}
				state = CommandStateFailed
			}
			if state != "" {
				if _, err = exec.Exec(ctx, `UPDATE mdm_commands SET state=$2,plist='',completed_at=now(),acknowledged_at=CASE WHEN $2='acknowledged' THEN now() ELSE acknowledged_at END,error_message=CASE WHEN $2='failed' THEN 'relay_command_failed' ELSE NULL END WHERE command_uuid=$1`, w.id, state); err != nil {
					return err
				}
				if state == CommandStateAcked {
					refreshEnrollment = w.enrollment
				}

				continue
			}
			if !exists {
				if !relayDeliveryReady() || !relaysecure.IsCommand([]byte(w.body)) {
					return errors.New("relay delivery unavailable")
				}
				if _, err = nanoEnqueueRaw(ctx, w.enrollment, []byte(w.body)); err != nil {
					return errors.New("relay enqueue will retry")
				}
			} else {
				_, _ = nudgeComplianceCommand(ctx, w.enrollment)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if refreshEnrollment != "" {
		RecordBlackbox(ctx, id, "management", "relay.profile_acknowledged", "info", map[string]any{"request_type": "InstallProfile"})
		_, err = enqueueCommand(ctx, id, refreshEnrollment, ProfileListCommandPlist(), CommandPurposeProfileList, "")
		if errors.Is(err, errCommandDuplicatePending) {
			return nil
		}
	}
	return err
}
