package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Called with the device and episode locked. NanoMDM HTTP enqueue never waits
// for a webhook. A lost/ambiguous HTTP response retains the authoritative UUID.
func dispatchRemediationCommand(ctx context.Context, tx sqlExecutor, r IOSAppRemediation) error {
	cmd, err := lookupCommandByUUID(ctx, r.Command.String())
	if err != nil {
		return err
	}
	var kind string
	var prepared time.Time
	var retired *time.Time
	if err = tx.QueryRow(ctx, `SELECT kind,prepared_at,retired_at FROM ios_app_remediation_commands WHERE command_uuid=$1`, r.Command).Scan(&kind, &prepared, &retired); err != nil {
		return err
	}
	if retired != nil {
		_, err = tx.Exec(ctx, `UPDATE ios_app_remediations SET current_command_uuid=NULL,state=CASE WHEN $2='takeover' THEN 'confirming' ELSE state END,confirmation_at=CASE WHEN $2='takeover' THEN NULL ELSE confirmation_at END WHERE id=$1`, r.ID, kind)
		return err
	}
	exists, active, stored, err := remoteAppCommandResult(ctx, complianceDispatch{command: cmd.CommandUUID, enrollment: cmd.EnrollmentID}, true)
	if err != nil {
		return nil
	} // Reader/transport failure cannot consume an attempt.
	if stored != nil {
		if err := applyRemediationReport(ctx, tx, r, cmd, stored.report, stored.receipt); err != nil {
			return err
		}
		if stored.report.Status != "NotNow" || oneOf(kind, "takeover", "remove") {
			return nil
		}
	}
	if (kind == "takeover" || kind == "remove") && !remediationFresh(r.ConfirmationAt, time.Now().UTC()) {
		// The live freshness window retires queued stale commands too. If delivery
		// already occurred, wait for its authoritative result; never start a prompt
		// again just because the clock advanced.
		var delivered *time.Time
		if err = tx.QueryRow(ctx, `SELECT delivered_at FROM ios_app_remediation_commands WHERE command_uuid=$1`, cmd.CommandUUID).Scan(&delivered); err != nil {
			return err
		}
		if delivered == nil {
			next := "confirming"
			if kind == "remove" {
				next = "managed"
			}
			return retireRemediationCommand(ctx, tx, r, cmd.CommandUUID, next)
		}
	}
	if exists && !active {
		return nil
	} // An unknown terminal outcome cannot justify deletion/re-prompting.
	if !exists {
		if _, err = tx.Exec(ctx, `UPDATE ios_app_remediation_commands SET dispatched_at=COALESCE(dispatched_at,now()) WHERE command_uuid=$1`, cmd.CommandUUID); err != nil {
			return err
		}
		_, err = nanoEnqueueRaw(ctx, cmd.EnrollmentID, []byte(cmd.Plist))
	} else {
		_, err = nudgeComplianceCommand(ctx, cmd.EnrollmentID)
	}
	// Operational failure is deliberately not a management rejection.
	if err != nil {
		_, err = tx.Exec(ctx, `UPDATE ios_app_remediations SET reconcile_at=now()+interval '1 minute' WHERE id=$1`, r.ID)
	}
	return err
}

func retireRemediationCommand(ctx context.Context, tx sqlExecutor, r IOSAppRemediation, command uuid.UUID, next string) error {
	if _, err := tx.Exec(ctx, `UPDATE ios_app_remediation_commands SET retired_at=COALESCE(retired_at,now()) WHERE command_uuid=$1`, command); err != nil {
		return err
	}
	if err := updateCommandState(ctx, command, CommandStateFailed, "remediation evidence expired"); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE ios_app_remediations SET current_command_uuid=NULL,state=$2,confirmation_at=NULL,reconcile_at=now(),updated_at=now() WHERE id=$1`, r.ID, next)
	if err != nil {
		return err
	}
	return refreshRemediationIncident(ctx, r)
}

func acceptRemediationReport(ctx context.Context, cmd mdmCommandRow, report commandReport) error {
	if report.CommandUUID != cmd.CommandUUID.String() {
		return fmt.Errorf("remediation correlation mismatch")
	}
	if report.EnrollmentID != "" && normalizeNanoEnrollmentID(report.EnrollmentID) != normalizeNanoEnrollmentID(cmd.EnrollmentID) {
		return fmt.Errorf("remediation enrollment mismatch")
	}
	if report.UDID != "" && normalizeNanoEnrollmentID(report.UDID) != normalizeNanoEnrollmentID(cmd.EnrollmentID) {
		return fmt.Errorf("remediation device mismatch")
	}
	_, _, stored, err := remoteAppCommandResult(ctx, complianceDispatch{command: cmd.CommandUUID, enrollment: cmd.EnrollmentID}, true)
	if err != nil {
		return err
	}
	if stored == nil || stored.report.Status != report.Status {
		return fmt.Errorf("canonical remediation result unavailable")
	}
	report, receipt := stored.report, stored.receipt
	return acceptRemediationReportWithReceipt(ctx, cmd, report, receipt)
}

func acceptRemediationReportWithReceipt(ctx context.Context, cmd mdmCommandRow, report commandReport, receipt complianceResultReceipt) error {
	if report.CommandUUID != cmd.CommandUUID.String() {
		return fmt.Errorf("remediation correlation mismatch")
	}
	var id uuid.UUID
	if err := dbForContext(ctx).QueryRow(ctx, `SELECT episode_id FROM ios_app_remediation_commands WHERE command_uuid=$1`, cmd.CommandUUID).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	return complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		r, current, err := lockRemediation(ctx, tx, id)
		if err != nil {
			return err
		}
		if !current {
			return cancelRemediation(ctx, tx, r, "enrollment_ended")
		}
		if r.CompletedAt != nil {
			return nil
		}
		// Policy removal cancels future actions even when this is a late Managed
		// response. The already-managed app is intentionally left managed in v1.
		always, err := remediationAlwaysBlock(ctx, r.Device, r.Bundle)
		if err != nil {
			return err
		}
		if !always {
			return cancelRemediation(ctx, tx, r, "restriction_removed")
		}
		return applyRemediationReport(ctx, tx, r, cmd, report, receipt)
	})
}

func applyRemediationReport(ctx context.Context, tx sqlExecutor, r IOSAppRemediation, cmd mdmCommandRow, report commandReport, receipt complianceResultReceipt) error {
	if r.Command == nil || *r.Command != cmd.CommandUUID || cmd.DeviceID != r.Device || report.CommandUUID != cmd.CommandUUID.String() {
		return nil
	}
	var kind string
	var prepared time.Time
	var processed, retired *time.Time
	if err := tx.QueryRow(ctx, `SELECT kind,prepared_at,processed_at,retired_at FROM ios_app_remediation_commands WHERE command_uuid=$1 AND episode_id=$2 FOR UPDATE`, cmd.CommandUUID, r.ID).Scan(&kind, &prepared, &processed, &retired); err != nil {
		return err
	}
	if processed != nil || retired != nil {
		return nil
	}
	if report.Status == "NotNow" {
		// Never count busy/offline as rejection. A subsequent delivery still goes
		// through the evidence/policy gate and can expire safely.
		// Busy is proof that this delivery did not execute. Retire destructive
		// commands and reconfirm rather than reusing their aging evidence. This
		// preserves history and makes duplicate NotNow responses harmless.
		if oneOf(kind, "takeover", "remove") {
			next := "confirming"
			if kind == "remove" {
				next = "managed"
			}
			return retireRemediationCommand(ctx, tx, r, cmd.CommandUUID, next)
		}
		return updateCommandState(ctx, cmd.CommandUUID, CommandStateNotNow, "")
	}
	next, reason := r.State, ""
	managed := r.LastManagedState
	var confirmed *time.Time
	complete := false
	rejected := false
	if report.Status != "Acknowledged" {
		next = "failed"
		reason = "mdm_command_unavailable"
	} else {
		switch kind {
		case "confirm", "removal_confirm", "verify":
			evidence, err := complianceReport(report, map[string]string{r.Bundle: r.Bundle})
			observed := trustedComplianceObservation(receipt, prepared, time.Now().UTC())
			if err != nil {
				next = "failed"
				reason = "invalid_confirmation"
				break
			}
			if !remediationFresh(observed, time.Now().UTC()) {
				switch kind {
				case "confirm":
					next = "confirming"
				case "removal_confirm":
					next = "managed"
				default:
					next = "verifying_removal"
				}
				break
			}
			if evidence[r.Bundle].Observation == "absent" {
				switch kind {
				case "verify":
					next = "removed"
					complete = true
				case "removal_confirm":
					next = "failed"
					reason = "app_disappeared_after_handoff"
				default:
					return cancelRemediation(ctx, tx, r, "app_disappeared")
				}
			} else if kind == "verify" {
				next = "failed"
				reason = "removal_not_confirmed"
			} else {
				reason = remediationEligibility(r.Bundle, report.InstalledApps[0])
				if reason != "" {
					return cancelRemediation(ctx, tx, r, reason)
				}
				next = "confirmed"
				if kind == "removal_confirm" {
					next = "removal_ready"
				}
				confirmed = observed
			}
		case "takeover", "status":
			managed = ""
			if kind == "takeover" && (report.Identifier == "" || report.Identifier == r.Bundle) {
				managed = report.State
			}
			if kind == "status" {
				if len(report.ManagedApps) == 1 {
					managed = report.ManagedApps[r.Bundle].Status
				}
			}
			if !oneOf(managed, "Managed", "ManagementRejected", "ManagedButUninstalled", "Failed", "UserRejected", "UpdateRejected", "Queued", "NeedsRedemption", "Redeeming", "Prompting", "PromptingForLogin", "ValidatingPurchase", "Installing", "UserInstalledApp", "PromptingForUpdate", "PromptingForUpdateLogin", "ValidatingUpdate", "Updating", "PromptingForManagement", "Unknown") {
				managed = "Unknown"
			}
			switch managed {
			case "Managed":
				next = "managed"
			case "ManagementRejected":
				rejected = true
				next = "rejected"
			case "ManagedButUninstalled":
				next = "failed"
				reason = "app_disappeared_after_handoff"
			case "Failed", "UserRejected", "UpdateRejected":
				next = "failed"
				reason = "management_unavailable"
			default:
				next = "awaiting_user"
			}
		case "remove":
			next = "verifying_removal"
		}
	}
	count, exhausted := r.RejectionCount, r.Exhausted
	var retry *time.Time
	if rejected {
		count++
		if count >= 3 || exhausted || r.Manual {
			exhausted = true
			next = "exhausted"
		} else {
			delay := 10 * time.Minute
			if count == 2 {
				delay = time.Hour
			}
			at := time.Now().UTC().Add(delay)
			retry = &at
		}
	}
	commandState := CommandStateAcked
	if report.Status != "Acknowledged" {
		commandState = CommandStateFailed
	}
	if err := updateCommandState(ctx, cmd.CommandUUID, commandState, ""); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE ios_app_remediation_commands SET processed_at=now() WHERE command_uuid=$1`, cmd.CommandUUID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE ios_app_remediations SET state=$2,reason=$3,last_managed_state=$4,rejection_count=$5,automatic_attempts_exhausted=$6,next_retry_at=$7,confirmation_at=COALESCE($8,confirmation_at),current_command_uuid=NULL,completed_at=CASE WHEN $9 THEN now() ELSE completed_at END,updated_at=now(),reconcile_at=now()+CASE WHEN $2='awaiting_user' THEN interval '30 seconds' ELSE interval '0 seconds' END WHERE id=$1`, r.ID, next, reason, managed, count, exhausted, retry, confirmed, complete)
	if err != nil {
		return err
	}
	if complete {
		// Let the same compliance incident resolve from this exact, fresh absence.
		apps, err := loadComplianceApps(ctx, r.Device, r.Generation)
		if err != nil {
			return err
		}
		if a := apps[r.Bundle]; a != nil {
			var student uuid.UUID
			if err = tx.QueryRow(ctx, `SELECT student_id FROM devices WHERE id=$1`, r.Device).Scan(&student); err != nil {
				return err
			}
			a.Observation = "absent"
			a.ResolutionReason = "app_absent"
			now := time.Now().UTC()
			a.ObservedAt = &now
			if err = observeComplianceApp(ctx, r.Device, student, r.Generation, a, now, true, false, "remediation:"+r.ID.String()); err != nil {
				return err
			}
			a.IncidentID = nil
			a.FirstDetectedAt = nil
			if err = saveComplianceApp(ctx, r.Device, r.Generation, a); err != nil {
				return err
			}
		}
	}
	if err := refreshRemediationIncident(ctx, r); err != nil {
		return err
	}
	if rejected && exhausted {
		return notifyRemediationExhausted(ctx, tx, r.ID)
	}
	return nil
}

func notifyRemediationExhausted(ctx context.Context, tx sqlExecutor, id uuid.UUID) error {
	// One durable delivery per episode, including manual rejections. The normal
	// Alerts v2 dispatcher owns token deduplication, retries and ownership checks.
	_, err := tx.Exec(ctx, `WITH notified AS (
 UPDATE ios_app_remediations r SET notified_at=now() FROM ios_compliance_apps a
 WHERE r.id=$1 AND r.notified_at IS NULL AND a.device_id=r.device_id AND a.generation=r.generation AND a.bundle_id=r.bundle_id AND a.incident_id IS NOT NULL
 RETURNING a.incident_id,r.id)
 INSERT INTO incident_deliveries(incident_id,user_id,audience,reason,version)
 SELECT n.incident_id,u.id,'teacher','remediation_exhausted:'||n.id::text,i.version FROM notified n JOIN incidents i ON i.id=n.incident_id JOIN users s ON s.id=i.student_id JOIN users u ON u.id=s.created_by WHERE u.is_active AND u.role IN ('teacher','dev') ON CONFLICT DO NOTHING`, id)
	return err
}
