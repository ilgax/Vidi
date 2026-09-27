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

func complianceTransaction(ctx context.Context, fn func(context.Context, sqlExecutor) error) error {
	return incidentTransaction(ctx, fn)
}

type IOSComplianceProjection struct {
	Remediation      *IOSAppRemediation `json:"remediation,omitempty"`
	BundleID         string             `json:"bundle_id"`
	DisplayName      string             `json:"display_name"`
	FirstDetectedAt  *time.Time         `json:"first_detected_at,omitempty"`
	LastDetectedAt   *time.Time         `json:"last_detected_at,omitempty"`
	ObservedAt       *time.Time         `json:"observed_at,omitempty"`
	ResolutionReason string             `json:"resolution_reason,omitempty"`
}

type complianceApp struct {
	IOSComplianceProjection
	Observation     string
	Sequence        int64
	ApplicableSince time.Time
	Applies         bool
	IncidentID      *uuid.UUID
}

func loadComplianceApps(ctx context.Context, device, generation uuid.UUID) (map[string]*complianceApp, error) {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT bundle_id,display_name,observation,first_detected_at,last_detected_at,observed_at,source_sequence,applicable_since,applies,resolution_reason,incident_id FROM ios_compliance_apps WHERE device_id=$1 AND generation=$2`, device, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := map[string]*complianceApp{}
	for rows.Next() {
		a := &complianceApp{}
		if err = rows.Scan(&a.BundleID, &a.DisplayName, &a.Observation, &a.FirstDetectedAt, &a.LastDetectedAt, &a.ObservedAt, &a.Sequence, &a.ApplicableSince, &a.Applies, &a.ResolutionReason, &a.IncidentID); err != nil {
			return nil, err
		}
		apps[a.BundleID] = a
	}
	return apps, rows.Err()
}

func observeComplianceApp(ctx context.Context, device, student, generation uuid.UUID, app *complianceApp, at time.Time, healthy, reevaluate bool, source string) error {
	remediation, err := loadRemediationProjection(ctx, device, generation, app.BundleID)
	if err != nil {
		return err
	}
	app.Remediation = remediation
	id, err := ObserveIncident(ctx, IncidentObservation{
		Type: iosComplianceIncident, Key: device.String() + ":" + generation.String() + ":" + app.BundleID,
		OccurrenceKey: source, DeviceID: &device, StudentID: &student, At: at,
		Healthy: healthy, Impacted: !healthy, Confirmed: false, Reevaluate: reevaluate,
		ResolutionReason: app.ResolutionReason, Details: map[string]any{"app_compliance": app.IOSComplianceProjection},
	})
	if err != nil {
		return err
	}
	if id == uuid.Nil && !healthy && !reevaluate {
		// A bypass may begin after the projector's initial check. Keep the
		// accepted source pending rather than losing a suppressed engine call.
		return fmt.Errorf("compliance incident observation deferred")
	}
	if id != uuid.Nil {
		app.IncidentID = &id
	}
	return nil
}

func saveComplianceApp(ctx context.Context, device, generation uuid.UUID, a *complianceApp) error {
	_, err := dbForContext(ctx).Exec(ctx, `INSERT INTO ios_compliance_apps(device_id,generation,bundle_id,display_name,observation,first_detected_at,last_detected_at,observed_at,source_sequence,applicable_since,applies,resolution_reason,incident_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT(device_id,generation,bundle_id) DO UPDATE SET display_name=$4,observation=$5,first_detected_at=$6,last_detected_at=$7,observed_at=$8,source_sequence=$9,applicable_since=$10,applies=$11,resolution_reason=$12,incident_id=$13`,
		device, generation, a.BundleID, a.DisplayName, a.Observation, a.FirstDetectedAt, a.LastDetectedAt, a.ObservedAt, a.Sequence, a.ApplicableSince, a.Applies, a.ResolutionReason, a.IncidentID)
	return err
}

func reconcileComplianceApps(ctx context.Context, device, student, generation uuid.UUID, policy map[string]string, now time.Time, ended bool) error {
	apps, err := loadComplianceApps(ctx, device, generation)
	if err != nil {
		return err
	}
	for id, a := range apps {
		_, applies := policy[id]
		if a.Applies && (!applies || ended) {
			a.ResolutionReason = "restriction_no_longer_applies"
			if ended {
				a.ResolutionReason = "monitoring_ended"
			}
			if err = observeComplianceApp(ctx, device, student, generation, a, now, true, false, ""); err != nil {
				return err
			}
			a.Applies = false
			if err = saveComplianceApp(ctx, device, generation, a); err != nil {
				return err
			}
		} else if a.Applies && a.IncidentID != nil {
			// Presentation only: never restamp or reinterpret a cached installation.
			if err = observeComplianceApp(ctx, device, student, generation, a, now, false, true, ""); err != nil {
				return err
			}
		}
	}
	if ended {
		return nil
	}
	for id, label := range policy {
		if a := apps[id]; a != nil && a.Applies {
			continue
		}
		a := &complianceApp{IOSComplianceProjection: IOSComplianceProjection{BundleID: id, DisplayName: label}, Observation: "unknown", ApplicableSince: now, Applies: true}
		if old := apps[id]; old != nil {
			a.Sequence = old.Sequence
		}
		if err = saveComplianceApp(ctx, device, generation, a); err != nil {
			return err
		}
	}
	return nil
}

// Both webhook delivery and worker recovery use NanoMDM's canonical stored
// result and receipt time. A retried webhook is not a new device observation.
func acceptComplianceReport(ctx context.Context, cmd mdmCommandRow, report commandReport) error {
	if err := validateComplianceCorrelation(cmd, report); err != nil {
		return err
	}
	if report.Status == "NotNow" {
		return acceptComplianceReportWithReceipt(ctx, cmd, report, complianceResultReceipt{})
	}
	_, _, stored, err := remoteComplianceResult(ctx, complianceDispatch{command: cmd.CommandUUID, enrollment: cmd.EnrollmentID})
	if errors.Is(err, errInvalidStoredComplianceResult) {
		return acceptComplianceReportWithReceipt(ctx, cmd, commandReport{CommandUUID: cmd.CommandUUID.String(), Status: "InvalidStoredResponse"}, complianceResultReceipt{})
	}
	if err != nil {
		return err
	}
	if stored == nil || stored.report.Status != report.Status {
		return fmt.Errorf("canonical compliance result unavailable")
	}
	return acceptComplianceReportWithReceipt(ctx, cmd, stored.report, stored.receipt)
}

const complianceEvidenceMaxAge = 15 * time.Minute
const complianceClockSkew = 2 * time.Second

type complianceResultReceipt struct {
	observedAt, clockStartedAt *time.Time
}

func trustedComplianceObservation(receipt complianceResultReceipt, prepared, accepted time.Time) *time.Time {
	if receipt.observedAt == nil || receipt.clockStartedAt == nil || prepared.Before(*receipt.clockStartedAt) {
		return nil
	}
	at := receipt.observedAt.UTC()
	if at.Before(prepared.Add(-complianceClockSkew)) || at.After(accepted.Add(complianceClockSkew)) {
		return nil
	}
	return &at
}

func validateComplianceCorrelation(cmd mdmCommandRow, report commandReport) error {
	if cmd.RequestType != "InstalledApplicationList" || report.CommandUUID != cmd.CommandUUID.String() {
		return fmt.Errorf("compliance command correlation failed")
	}
	if report.EnrollmentID != "" && normalizeNanoEnrollmentID(report.EnrollmentID) != normalizeNanoEnrollmentID(cmd.EnrollmentID) {
		return fmt.Errorf("compliance enrollment correlation failed")
	}
	if report.UDID != "" && report.EnrollmentID == "" && normalizeNanoEnrollmentID(report.UDID) != normalizeNanoEnrollmentID(cmd.EnrollmentID) {
		return fmt.Errorf("compliance device correlation failed")
	}
	return nil
}

// response_at records the first Core acceptance; observed_at is independently
// trusted device-result receipt time. Neither changes on duplicate delivery.
func acceptComplianceReportWithReceipt(ctx context.Context, cmd mdmCommandRow, report commandReport, receipt complianceResultReceipt) error {
	if err := validateComplianceCorrelation(cmd, report); err != nil {
		return err
	}
	return complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		var generation uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT generation FROM ios_compliance_scans WHERE command_uuid=$1 AND device_id=$2`, cmd.CommandUUID, cmd.DeviceID).Scan(&generation); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			} // Pruned terminal scan: never resurrect evidence.
			return err
		}
		var current bool
		if err := tx.QueryRow(ctx, `SELECT d.ios_enrollment_generation=e.generation AND d.removed_at IS NULL FROM ios_compliance_enrollments e JOIN devices d ON d.id=e.device_id WHERE e.device_id=$1 AND e.generation=$2 FOR UPDATE OF e`, cmd.DeviceID, generation).Scan(&current); err != nil {
			return err
		}
		var raw []byte
		var state string
		var prepared, accepted time.Time
		if err := tx.QueryRow(ctx, `SELECT requested_apps,state,prepared_at,clock_timestamp() FROM ios_compliance_scans WHERE command_uuid=$1 FOR UPDATE`, cmd.CommandUUID).Scan(&raw, &state, &prepared, &accepted); err != nil {
			return err
		}
		if oneOf(state, "accepted", "failed", "retired") {
			return nil
		}
		if report.EnrollmentID != "" {
			if _, err := tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET visibility='limited' WHERE device_id=$1 AND generation=$2`, cmd.DeviceID, generation); err != nil {
				return err
			}
		}
		if !current {
			_, err := tx.Exec(ctx, `UPDATE ios_compliance_scans SET state='retired',processed_at=now() WHERE command_uuid=$1`, cmd.CommandUUID)
			return err
		}
		if report.Status == "NotNow" {
			if err := updateCommandState(ctx, cmd.CommandUUID, CommandStateNotNow, "device busy"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE ios_compliance_scans SET state='not_now',retry_at=now()+interval '15 minutes' WHERE command_uuid=$1`, cmd.CommandUUID)
			return err
		}
		var requested map[string]string
		if err := json.Unmarshal(raw, &requested); err != nil {
			return err
		}
		next := "failed"
		var result []byte
		technical := true
		if report.Status == "Acknowledged" {
			evidence, err := complianceReport(report, requested)
			if err == nil {
				result, err = json.Marshal(evidence)
				if err != nil {
					return err
				}
				next = "accepted"
				technical = false
			}
		}
		commandState := CommandStateFailed
		if next == "accepted" {
			commandState = CommandStateAcked
		}
		if err := updateCommandState(ctx, cmd.CommandUUID, commandState, ""); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE ios_compliance_scans SET state=$2,result=$3,response_at=$5,observed_at=$6,technical_failure=$4,lease_until=NULL,retry_at=now() WHERE command_uuid=$1`, cmd.CommandUUID, next, result, technical, accepted, trustedComplianceObservation(receipt, prepared, accepted))
		return err
	})
}

func projectComplianceResults(ctx context.Context) error {
	keys, err := loadComplianceKeys()
	if err != nil {
		return err
	}
	visited := []uuid.UUID{}
	for n := 0; n < 50; n++ {
		found := false
		var retrySequence int64
		err := complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
			// Device/enrollment first, then scan: the same order as acknowledgements and policy reconciliation.
			var device, generation, student uuid.UUID
			var ended bool
			var visibility string
			var osVersion string
			var watermark int64
			var due *time.Time
			err := tx.QueryRow(ctx, `SELECT e.device_id,e.generation,d.student_id,d.removed_at IS NOT NULL OR d.ios_enrollment_generation<>e.generation,e.visibility,e.last_sequence,COALESCE(d.os_version,''),e.due_since
    FROM ios_compliance_enrollments e JOIN devices d ON d.id=e.device_id WHERE NOT(e.device_id=ANY($1::uuid[])) AND EXISTS(SELECT 1 FROM ios_compliance_scans s WHERE s.device_id=e.device_id AND s.generation=e.generation AND s.response_at IS NOT NULL AND s.processed_at IS NULL AND s.retry_at<=now())
    ORDER BY e.device_id LIMIT 1 FOR UPDATE OF e SKIP LOCKED`, visited).Scan(&device, &generation, &student, &ended, &visibility, &watermark, &osVersion, &due)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			visited = append(visited, device)
			if IsDevMode(ctx, device) {
				return nil
			}
			if _, err = reconcileComplianceEnrollment(ctx, keys, time.Now().UTC(), &device, &generation); err != nil {
				return err
			}
			var required *time.Time
			if err = tx.QueryRow(ctx, `SELECT due_since,required_at FROM ios_compliance_enrollments WHERE device_id=$1 AND generation=$2`, device, generation).Scan(&due, &required); err != nil {
				return err
			}
			var sequence int64
			var scan uuid.UUID
			var state string
			var prepared time.Time
			var observed *time.Time
			var raw []byte
			err = tx.QueryRow(ctx, `SELECT sequence,id,state,prepared_at,observed_at,result FROM ios_compliance_scans WHERE device_id=$1 AND generation=$2 AND response_at IS NOT NULL AND processed_at IS NULL AND retry_at<=now() ORDER BY sequence LIMIT 1 FOR UPDATE`, device, generation).Scan(&sequence, &scan, &state, &prepared, &observed, &raw)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // Reconciliation retired the ended enrollment.
			}
			if err != nil {
				return err
			}
			retrySequence = sequence
			policy, _, err := compliancePolicy(ctx, device, time.Now().UTC())
			if err != nil {
				return err
			}
			if err = reconcileComplianceApps(ctx, device, student, generation, policy, time.Now().UTC(), ended); err != nil {
				return err
			}
			if !ended && state == "accepted" && sequence > watermark {
				now := time.Now().UTC()
				// Old or unknown timing remains useful in scan history, but cannot
				// mutate current presence, incidents or a newer due obligation.
				fresh := observed != nil && !observed.Before(now.Add(-complianceEvidenceMaxAge)) && !observed.After(now.Add(complianceClockSkew)) && (due == nil || !observed.Before(*due)) && (required == nil || !observed.Before(*required))
				if !fresh {
					retryAt := now
					if observed == nil {
						retryAt = now.Add(5 * time.Minute)
					}
					if _, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET last_sequence=$3,follow_up=true,freshness='unknown',due_since=COALESCE(due_since,$4),required_at=GREATEST(required_at,$4),reconcile_at=$5 WHERE device_id=$1 AND generation=$2`, device, generation, sequence, now, retryAt); err != nil {
						return err
					}
					_, err = tx.Exec(ctx, `UPDATE ios_compliance_scans SET processed_at=now(),state='retired' WHERE sequence=$1`, sequence)
					return err
				}
				received := *observed
				var result map[string]complianceEvidence
				if err = json.Unmarshal(raw, &result); err != nil {
					return err
				}
				apps, err := loadComplianceApps(ctx, device, generation)
				if err != nil {
					return err
				}
				complete := visibility == "device"
				for id, a := range apps {
					if !a.Applies {
						continue
					}
					evidence, covered := result[id]
					if !covered || prepared.Before(a.ApplicableSince) || sequence <= a.Sequence || (a.ObservedAt != nil && received.Before(*a.ObservedAt)) {
						complete = false
						continue
					}
					if evidence.Observation == "absent" && !complianceCanProveAbsence(visibility, id, osVersion) {
						complete = false
						continue
					}
					a.Sequence = sequence
					a.ObservedAt = &received
					a.DisplayName = evidence.Name
					if evidence.Observation == "installing" {
						complete = false
						// In-progress is neither a new proven installation nor proof of removal.
						if a.Observation != "present" {
							a.Observation = "installing"
						}
					} else {
						a.Observation = evidence.Observation
						a.ResolutionReason = ""
						if evidence.Observation == "present" {
							if a.FirstDetectedAt == nil || (a.IncidentID == nil) {
								a.FirstDetectedAt = &received
							}
							a.LastDetectedAt = &received
						} else {
							a.ResolutionReason = "app_absent"
						}
						source := "ios-compliance:" + scan.String() + ":" + id + ":" + evidence.Observation
						if err = observeComplianceApp(ctx, device, student, generation, a, received, evidence.Observation == "absent", false, source); err != nil {
							return err
						}
						if evidence.Observation == "absent" {
							a.FirstDetectedAt = nil
							a.IncidentID = nil
						}
					}
					if err = saveComplianceApp(ctx, device, generation, a); err != nil {
						return err
					}
				}
				freshness := "unknown"
				if complete && len(policy) > 0 {
					freshness = "checked"
				}
				if _, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET last_sequence=$3,last_success_at=CASE WHEN $4 THEN $5 ELSE last_success_at END,due_since=CASE WHEN $4 THEN NULL ELSE due_since END,required_at=CASE WHEN $4 THEN NULL ELSE required_at END,follow_up=CASE WHEN $4 THEN false ELSE follow_up END,freshness=$6,reconcile_at=now() WHERE device_id=$1 AND generation=$2`, device, generation, sequence, complete && len(policy) > 0, received, freshness); err != nil {
					return err
				}
			} else if state == "failed" && !ended {
				if _, err = tx.Exec(ctx, `UPDATE ios_compliance_enrollments SET follow_up=true,freshness='unavailable',reconcile_at=now()+interval '5 minutes' WHERE device_id=$1 AND generation=$2`, device, generation); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `UPDATE ios_compliance_scans SET processed_at=now(),state=CASE WHEN state='accepted' THEN 'retired' ELSE state END WHERE sequence=$1`, sequence)
			return err
		})
		if err != nil {
			if retrySequence == 0 {
				return err
			}
			slog.Error("iOS compliance source projection failed", "error_code", "compliance_projection_failed")
			if _, retryErr := dbForContext(ctx).Exec(ctx, "UPDATE ios_compliance_scans SET retry_at=now()+interval '5 minutes' WHERE sequence=$1 AND processed_at IS NULL", retrySequence); retryErr != nil {
				return retryErr
			}
		}
		if !found {
			break
		}
	}
	return nil
}
