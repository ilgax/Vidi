package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// StartIOSComplianceWorker validates recoverable key material before any work.
// One bounded worker per Core, with database claims shared across replicas.
func StartIOSComplianceWorker(ctx context.Context) error {
	keys, err := loadComplianceKeys()
	if err != nil {
		return err
	}
	rows, err := dbForContext(ctx).Query(ctx, `SELECT DISTINCT seed_key_version FROM ios_compliance_enrollments`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var version string
		if err = rows.Scan(&version); err != nil {
			rows.Close()
			return err
		}
		if keys.keys[version] == nil {
			rows.Close()
			return fmt.Errorf("retained compliance seed key version is unavailable")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	SafeGo(func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			run, cancel := context.WithTimeout(ctx, 45*time.Second)
			if err := runCompliancePass(run, keys); err != nil {
				// Errors carry no seed, schedule, command body, or arbitrary MDM payload.
				slog.Error("iOS app compliance worker failed", "error_code", "compliance_worker_failure")
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	return nil
}

func runCompliancePass(ctx context.Context, keys complianceKeys) error {
	on, err := IsMaintenanceMode(ctx)
	if err != nil || on {
		return err
	}
	if err = initializeComplianceEnrollments(ctx, keys); err != nil {
		return err
	}
	if err = projectComplianceResults(ctx); err != nil {
		return err
	}
	for n := 0; n < 50; n++ {
		found, err := reconcileNextComplianceEnrollment(ctx, keys, time.Now().UTC())
		if err != nil {
			return err
		}
		if !found {
			break
		}
	}
	if err = dispatchComplianceCommands(ctx); err != nil {
		return err
	}
	if err = runRemediationPass(ctx); err != nil {
		return err
	}
	_, err = dbForContext(ctx).Exec(ctx, `DELETE FROM ios_compliance_scans WHERE sequence IN (SELECT s.sequence FROM ios_compliance_scans s WHERE s.processed_at<now()-interval '30 days' AND s.state IN ('retired','failed')
 AND (NOT s.technical_failure OR EXISTS(SELECT 1 FROM ios_compliance_scans newer WHERE newer.device_id=s.device_id AND newer.generation=s.generation AND newer.sequence>s.sequence AND newer.response_at IS NOT NULL)
 OR EXISTS(SELECT 1 FROM ios_compliance_enrollments e WHERE e.device_id=s.device_id AND e.generation=s.generation AND (e.ended_at IS NOT NULL OR e.requested_apps='{}'::jsonb)))
 ORDER BY s.processed_at LIMIT 1000)`)
	return err
}

func initializeComplianceEnrollments(ctx context.Context, keys complianceKeys) error {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT d.id,d.ios_enrollment_generation FROM devices d
 JOIN users u ON u.id=d.student_id WHERE d.platform='ios' AND d.removed_at IS NULL AND u.is_active AND d.management_ready_at IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM ios_compliance_enrollments e WHERE e.device_id=d.id AND e.generation=d.ios_enrollment_generation)
 ORDER BY d.id LIMIT 100`)
	if err != nil {
		return err
	}
	type enrollment struct{ device, generation uuid.UUID }
	var batch []enrollment
	for rows.Next() {
		var e enrollment
		if err = rows.Scan(&e.device, &e.generation); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, e := range batch {
		encrypted, fingerprint, err := keys.seal(e.device, e.generation)
		if err != nil {
			return fmt.Errorf("compliance seed generation failed")
		}
		_, err = dbForContext(ctx).Exec(ctx, `INSERT INTO ios_compliance_enrollments(device_id,generation,seed_ciphertext,seed_key_version,seed_fingerprint)
  SELECT id,ios_enrollment_generation,$3,$4,$5 FROM devices WHERE id=$1 AND ios_enrollment_generation=$2 AND removed_at IS NULL ON CONFLICT DO NOTHING`, e.device, e.generation, encrypted, keys.active, fingerprint)
		if err != nil {
			return err
		}
	}
	return nil
}

func reconcileNextComplianceEnrollment(ctx context.Context, keys complianceKeys, now time.Time) (bool, error) {
	return reconcileComplianceEnrollment(ctx, keys, now, nil, nil)
}

// A projector refreshes its enrollment's obligations under the same lock, so
// an hourly slot that became due during downtime cannot be missed by recovery.
func reconcileComplianceEnrollment(ctx context.Context, keys complianceKeys, now time.Time, target, targetGeneration *uuid.UUID) (bool, error) {
	found := false
	var failedDevice, failedGeneration uuid.UUID
	err := complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		var device, generation, student uuid.UUID
		var enrollment, version, fingerprint string
		var encrypted []byte
		var hour int64
		var slot, due, required *time.Time
		var wasMonitored, followUp, handled, ended bool
		err := tx.QueryRow(ctx, `SELECT e.device_id,e.generation,d.student_id,d.udid,e.seed_ciphertext,e.seed_key_version,e.policy_fingerprint,e.last_hour,e.slot_at,e.slot_handled,e.was_monitored,e.follow_up,e.due_since,e.required_at,
   d.removed_at IS NOT NULL OR d.ios_enrollment_generation<>e.generation OR NOT u.is_active
   FROM ios_compliance_enrollments e JOIN devices d ON d.id=e.device_id JOIN users u ON u.id=d.student_id
   WHERE e.ended_at IS NULL AND (($2::uuid IS NULL AND e.reconcile_at<=$1) OR (e.device_id=$2 AND e.generation=$3)) ORDER BY e.reconcile_at,e.device_id LIMIT 1 FOR UPDATE OF e SKIP LOCKED`, now, target, targetGeneration).Scan(&device, &generation, &student, &enrollment, &encrypted, &version, &fingerprint, &hour, &slot, &handled, &wasMonitored, &followUp, &due, &required, &ended)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		failedDevice, failedGeneration = device, generation
		if _, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET reconcile_at=$3 WHERE device_id=$1 AND generation=$2`, device, generation, now.Add(20*time.Second)); err != nil {
			return err
		}
		if IsDevMode(ctx, device) && !ended {
			_, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET was_monitored=false,freshness='bypassed' WHERE device_id=$1 AND generation=$2`, device, generation)
			return err
		}
		policy, currentFingerprint, err := compliancePolicy(ctx, device, now)
		if err != nil {
			return err
		}
		if err = reconcileComplianceApps(ctx, device, student, generation, policy, now, ended); err != nil {
			return err
		}
		if ended {
			// NanoMDM clears the device queue at reenrollment; retain original UUID
			// correlation and never apply an old generation's late response.
			if _, err = tx.Exec(ctx, `UPDATE ios_compliance_scans SET state='retired',processed_at=COALESCE(processed_at,$3) WHERE device_id=$1 AND generation=$2 AND state IN ('prepared','pending','not_now','accepted')`, device, generation, now); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET ended_at=$3,freshness='monitoring_ended',due_since=NULL,required_at=NULL WHERE device_id=$1 AND generation=$2`, device, generation, now)
			return err
		}
		active, err := isStudentInActiveHoursAt(ctx, student, now)
		if err != nil {
			return err
		}
		seed, err := keys.open(device, generation, version, encrypted)
		if err != nil {
			slog.Error("iOS compliance seed unavailable", "device_id", device, "error_code", "seed_authentication_failed")
			_, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET freshness='unavailable',reconcile_at=$3 WHERE device_id=$1 AND generation=$2`, device, generation, now.Add(5*time.Minute))
			return err
		}
		currentHour := now.Unix() / 3600
		requireCheck := func(at time.Time) {
			if required == nil || required.Before(at) {
				required = &at
			}
		}
		if hour != currentHour {
			// A restart never replays the hourly backlog. At most one old due
			// obligation is retained alongside the independently scheduled current slot.
			if slot != nil && !handled && wasMonitored {
				monitored, err := isStudentInActiveHoursAt(ctx, student, *slot)
				if err != nil {
					return err
				}
				if monitored && len(policy) > 0 {
					followUp = true
					requireCheck(*slot)
					if due == nil {
						due = slot
					}
				}
			}
			hour = currentHour
			at := complianceSlot(seed, generation, hour)
			slot = &at
			handled = false
		}
		trigger := "catch_up"
		if currentFingerprint != fingerprint {
			followUp = true
			requireCheck(now)
			trigger = "policy_change"
		}
		if active && !wasMonitored {
			followUp = true
			requireCheck(now)
			trigger = "monitoring_resumed"
		}
		var hourlySlot *int64
		scheduled := now
		if !handled && slot != nil && !now.Before(*slot) {
			monitored, err := isStudentInActiveHoursAt(ctx, student, *slot)
			if err != nil {
				return err
			}
			handled = true
			if monitored && active && len(policy) > 0 {
				followUp = true
				requireCheck(*slot)
				hourlySlot = &hour
				scheduled = *slot
				trigger = "hourly"
				if due == nil {
					due = slot
				}
			}
		}
		freshness := ""
		if len(policy) == 0 {
			followUp = false
			due = nil
			required = nil
			freshness = "no_restrictions"
		}
		if !active {
			freshness = "outside_hours"
		}
		if active && len(policy) > 0 && followUp && due == nil {
			due = &now
		}
		if active && len(policy) > 0 && followUp && required == nil {
			requireCheck(*due)
		}
		if active && len(policy) > 0 && followUp {
			var pending bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ios_compliance_scans WHERE device_id=$1 AND state IN ('prepared','pending','not_now','accepted'))`, device).Scan(&pending); err != nil {
				return err
			}
			if !pending {
				if err = prepareComplianceCommand(ctx, tx, device, generation, enrollment, policy, currentFingerprint, trigger, hourlySlot, scheduled); err != nil {
					return err
				}
				followUp = false
			}
		}
		raw, err := json.Marshal(policy)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET policy_fingerprint=$3,requested_apps=$4,last_hour=$5,slot_at=$6,slot_handled=$7,was_monitored=$8,follow_up=$9,due_since=$10,
   freshness=CASE WHEN $11<>'' THEN $11 WHEN freshness IN ('no_restrictions','outside_hours','bypassed') THEN 'unknown' ELSE freshness END,
   required_at=$12 WHERE device_id=$1 AND generation=$2`, device, generation, currentFingerprint, raw, hour, slot, handled, active, followUp, due, freshness, required)
		return err
	})
	if err != nil && found && target == nil {
		slog.Error("iOS compliance reconciliation unavailable", "device_id", failedDevice, "error_code", "compliance_reconciliation_failed")
		_, retryErr := dbForContext(ctx).Exec(ctx, `UPDATE ios_compliance_enrollments SET reconcile_at=$3,freshness='unavailable' WHERE device_id=$1 AND generation=$2`, failedDevice, failedGeneration, now.Add(5*time.Minute))
		return found, retryErr
	}
	return found, err
}

// Transactional preparation uses the existing authoritative command insertion.
// No network call can precede both the final CommandUUID and scan linkage.
func prepareComplianceCommand(ctx context.Context, tx sqlExecutor, device, generation uuid.UUID, enrollment string, apps map[string]string, fingerprint, trigger string, hour *int64, scheduled time.Time) error {
	ids := make([]string, 0, len(apps))
	for id := range apps {
		ids = append(ids, id)
	}
	body, err := IOSAppComplianceCommandPlist(ids)
	if err != nil {
		return err
	}
	command := uuid.New()
	body = replaceCommandUUID(body, command.String())
	if _, err = insertQueuedCommandWithExecutor(ctx, tx, device, enrollment, command, body, CommandPurposeIOSAppCompliance, ""); err != nil {
		return err
	}
	raw, err := json.Marshal(apps)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO ios_compliance_scans(id,device_id,generation,command_uuid,requested_apps,policy_fingerprint,trigger,hourly_slot,scheduled_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, uuid.New(), device, generation, command, raw, fingerprint, trigger, hour, scheduled)
	return err
}
