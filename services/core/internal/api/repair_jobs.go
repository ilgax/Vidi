package api

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── Fix Issue repair workflow ─────────────────────────────────────────────────
//
// A repair job is a device-scoped state machine driven by NanoMDM command
// acknowledgements. The browser only polls the repair-job API; it never talks
// to NanoMDM.

// Repair job statuses.
const (
	RepairStatusHealthy              = "healthy"
	RepairStatusRepairing            = "repairing"
	RepairStatusRepaired             = "repaired"
	RepairStatusManualActionRequired = "manual_action_required"
	RepairStatusDeviceUnreachable    = "device_unreachable"
	RepairStatusManagementRemoved    = "management_removed"
	RepairStatusError                = "error"
)

const repairJobTimeout = 90 * time.Second

func deviceManagementRemoved(ctx context.Context, deviceID uuid.UUID) (bool, error) {
	var removedAt *time.Time
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT removed_at FROM devices WHERE id = $1`, deviceID,
	).Scan(&removedAt); err != nil {
		return false, err
	}
	return removedAt != nil, nil
}

// createRepairJob opens a new fix-issue job for the device. Opening the page
// never triggers MDM traffic; only an explicit Check Again / Fix Issue does.
func createRepairJob(ctx context.Context, deviceID uuid.UUID) (uuid.UUID, error) {
	jobID := uuid.New()
	_, err := dbForContext(ctx).Exec(ctx,
		`INSERT INTO repair_jobs (id, device_id, status, created_at, updated_at)
		 VALUES ($1, $2, $3, now(), now())`,
		jobID, deviceID, RepairStatusRepairing,
	)
	if err != nil {
		return uuid.Nil, fmt.Errorf("create repair job: %w", err)
	}
	if incidentsActive.Load() {
		if err := RecordIncidentRepair(ctx, jobID, RepairStatusRepairing); err != nil {
			slog.Warn("incident repair event failed", "err", err)
		}
	}
	return jobID, nil
}

type repairJob struct {
	ID           uuid.UUID
	DeviceID     uuid.UUID
	Status       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	CompletedAt  *time.Time
	Result       string
	ErrorMessage string
}

func loadRepairJob(ctx context.Context, jobID uuid.UUID) (repairJob, error) {
	var job repairJob
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT id, device_id, status, created_at, updated_at, completed_at, result, error_message
		 FROM repair_jobs WHERE id = $1`, jobID,
	).Scan(&job.ID, &job.DeviceID, &job.Status, &job.CreatedAt, &job.UpdatedAt,
		&job.CompletedAt, &job.Result, &job.ErrorMessage)
	if err != nil {
		return job, err
	}
	return job, nil
}

func updateRepairJob(ctx context.Context, jobID uuid.UUID, status string, result string) error {
	_, err := dbForContext(ctx).Exec(ctx,
		`UPDATE repair_jobs
		 SET status = $2, result = $3, updated_at = now(),
		     completed_at = CASE WHEN $4 THEN now() ELSE completed_at END
		 WHERE id = $1`,
		jobID, status, result, isTerminalRepairStatus(status),
	)
	if err == nil && incidentsActive.Load() {
		if e := RecordIncidentRepair(ctx, jobID, status); e != nil {
			slog.Warn("incident repair event failed", "err", e)
		}
	}
	return err
}

func isTerminalRepairStatus(status string) bool {
	switch status {
	case RepairStatusHealthy, RepairStatusRepaired, RepairStatusManualActionRequired,
		RepairStatusDeviceUnreachable, RepairStatusManagementRemoved, RepairStatusError:
		return true
	}
	return false
}

// runRepairWorkflow drives a fresh repair job to a terminal state:
//  1. Request ProfileList.
//  2. Request minimal DeviceInformation if cached inventory is stale.
//  3. Wait asynchronously for acknowledgements; each ack re-enters this
//     function through the webhook follow-up.
//  4. Compare actual against desired profile state, reinstall when missing or
//     outdated, then re-check.
//
// The function returns immediately; the job column is updated as commands
// come back so the page can poll progress and then stop after a timeout.
func runRepairWorkflow(ctx context.Context, jobID uuid.UUID, deviceID uuid.UUID) error {
	removed, err := deviceManagementRemoved(ctx, deviceID)
	if err != nil {
		_ = updateRepairJob(ctx, jobID, RepairStatusError, "device status unavailable")
		return err
	}
	if removed {
		return updateRepairJob(ctx, jobID, RepairStatusManagementRemoved, "management was removed")
	}
	enrollmentID, err := enrollmentIDForDevice(ctx, deviceID)
	if err != nil {
		_ = updateRepairJob(ctx, jobID, RepairStatusError, "enrollment id unavailable")
		return err
	}

	// Step 1: always ask for the profile list first.
	if _, err := enqueueCommand(ctx, deviceID, enrollmentID,
		ProfileListCommandPlist(), CommandPurposeProfileList, "",
	); err != nil {
		if err == errCommandDuplicatePending {
			// Already in flight; the webhook follow-up will pick it up.
		} else {
			_ = updateRepairJob(ctx, jobID, RepairStatusError, "MDM command failed")
			return err
		}
	}

	// Step 2: refresh inventory only when stale — never poll it.
	stale, err := inventoryIsStale(ctx, deviceID)
	if err != nil {
		_ = updateRepairJob(ctx, jobID, RepairStatusError, "inventory check failed")
		return err
	}
	if stale {
		if _, err := enqueueCommand(ctx, deviceID, enrollmentID,
			DeviceInformationCommandPlist(), CommandPurposeDeviceInformation, "",
		); err != nil && err != errCommandDuplicatePending {
			_ = updateRepairJob(ctx, jobID, RepairStatusError, "inventory refresh failed")
			return err
		}
	}

	_ = updateRepairJob(ctx, jobID, RepairStatusRepairing, "")
	return nil
}

// reconcileRepairJob re-evaluates the job after a ProfileList acknowledgement.
// Called from the webhook follow-up path.
func reconcileRepairJob(ctx context.Context, deviceID uuid.UUID) error {
	removed, err := deviceManagementRemoved(ctx, deviceID)
	if err != nil {
		return err
	}
	jobID, err := activeRepairJob(ctx, deviceID)
	if err != nil {
		return err
	}
	if jobID == uuid.Nil {
		return nil
	}
	if removed {
		return updateRepairJob(ctx, jobID, RepairStatusManagementRemoved, "management was removed")
	}

	missing := 0
	for _, desired := range desiredProfiles() {
		if desired.Ownership == "bootstrap" {
			continue
		}
		state, err := desiredRepairState(ctx, deviceID, desired)
		if err != nil {
			_ = updateRepairJob(ctx, jobID, RepairStatusError, "state check failed")
			return err
		}
		if state == profileStateMissing || state == profileStateOutdated || (desired.Resolve != nil && state != profileStateCurrent && state != "intentionally_absent") {
			missing++
		}
	}
	if missing == 0 {
		_ = updateRepairJob(ctx, jobID, RepairStatusRepaired, "profiles current")
		return nil
	}

	enrollmentID, err := enrollmentIDForDevice(ctx, deviceID)
	if err != nil {
		_ = updateRepairJob(ctx, jobID, RepairStatusError, "enrollment id unavailable")
		return err
	}
	for _, desired := range desiredProfiles() {
		if desired.Ownership == "bootstrap" {
			continue
		}
		state, err := desiredRepairState(ctx, deviceID, desired)
		if err != nil {
			return err
		}
		if desired.Reconcile != nil {
			if state != profileStateCurrent {
				if err := desired.Reconcile(ctx, deviceID); err != nil {
					_ = updateRepairJob(ctx, jobID, RepairStatusError, "profile reconciliation unavailable")
					return err
				}
			}
			continue
		}
		if state == profileStateMissing || state == profileStateOutdated {
			command, err := InstallProfileCommandPlistOrBuild(desired)
			if err != nil {
				_ = updateRepairJob(ctx, jobID, RepairStatusError, "profile build failed")
				return err
			}
			if err := enqueueProfileInstall(ctx, deviceID, enrollmentID, desired, command); err != nil {
				if err == errCommandDuplicatePending {
					continue
				}
				_ = updateRepairJob(ctx, jobID, RepairStatusError, "profile install failed")
				return err
			}
		}
	}
	// Still repairing; a subsequent ProfileList ack will flip it to repaired.
	_ = updateRepairJob(ctx, jobID, RepairStatusRepairing, "reinstalling profiles")
	return nil
}

// activeRepairJob returns the newest non-terminal repair job for a device.
func activeRepairJob(ctx context.Context, deviceID uuid.UUID) (uuid.UUID, error) {
	var jobID uuid.UUID
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT id FROM repair_jobs
		 WHERE device_id = $1 AND status = $2
		 ORDER BY created_at DESC LIMIT 1`,
		deviceID, RepairStatusRepairing,
	).Scan(&jobID)
	if err == pgx.ErrNoRows {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	return jobID, nil
}

// expireRepairJobs marks stale in-flight jobs unreachable. Called by the
// background cleanup loop.
func expireRepairJobs(ctx context.Context, now time.Time) {
	tag, err := dbForContext(ctx).Exec(ctx,
		`UPDATE repair_jobs
		 SET status = CASE WHEN EXISTS (
		       SELECT 1 FROM devices WHERE devices.id = repair_jobs.device_id AND devices.removed_at IS NOT NULL
		     ) THEN $3 ELSE $2 END,
		     result = CASE WHEN EXISTS (
		       SELECT 1 FROM devices WHERE devices.id = repair_jobs.device_id AND devices.removed_at IS NOT NULL
		     ) THEN 'management was removed' ELSE 'device did not respond in time' END,
		     updated_at = now(), completed_at = now()
		 WHERE status = $1 AND updated_at < now() - $4::interval`,
		RepairStatusRepairing, RepairStatusDeviceUnreachable, RepairStatusManagementRemoved,
		fmt.Sprintf("%d seconds", int64(repairJobTimeout/time.Second)),
	)
	if err != nil {
		slog.Warn("expire repair jobs failed", "err", err)
		return
	}
	if tag.RowsAffected() > 0 {
		slog.Info("expired stale repair jobs", "count", tag.RowsAffected())
	}
}

// StartRepairJobExpiry runs the periodic repair-job timeout sweep.
func StartRepairJobExpiry(stop <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				expireRepairJobs(ctx, time.Now())
				cancel()
			case <-stop:
				return
			}
		}
	}()
}
