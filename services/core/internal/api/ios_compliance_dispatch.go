package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type complianceDispatch struct {
	command, device, generation, student uuid.UUID
	enrollment, body                     string
}

type complianceStoredResult struct {
	report  commandReport
	receipt complianceResultReceipt
}

var errInvalidStoredComplianceResult = errors.New("invalid stored compliance result")

// The reader view admits only app-list results. A lost webhook can be replayed
// from NanoMDM's authenticated device-result store with the original UUID.
func remoteComplianceResult(ctx context.Context, work complianceDispatch) (bool, bool, *complianceStoredResult, error) {
	return remoteAppCommandResult(ctx, work, false)
}

func remoteAppCommandResult(ctx context.Context, work complianceDispatch, includeNotNow bool) (bool, bool, *complianceStoredResult, error) {
	if db.NanoMDMPool == nil {
		return false, false, nil, fmt.Errorf("NanoMDM compliance reader unavailable")
	}
	var active bool
	var status *string
	var raw *string
	var receipt complianceResultReceipt
	err := db.NanoMDMPool.QueryRow(ctx, `SELECT active,status,result,result_observed_at,compliance_clock_started_at FROM vidi_app_compliance_queue WHERE id=$1 AND command_uuid=$2`, work.enrollment, work.command.String()).Scan(&active, &status, &raw, &receipt.observedAt, &receipt.clockStartedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil, nil
	}
	if err != nil {
		return false, false, nil, err
	}
	if status != nil && (includeNotNow || *status != "NotNow") {
		var body []byte
		if raw != nil {
			body = []byte(*raw)
		}
		report, err := parseCommandReport(base64.StdEncoding.EncodeToString(body))
		if err != nil || report.CommandUUID != work.command.String() || report.Status != *status {
			return true, active, nil, errInvalidStoredComplianceResult
		}
		return true, active, &complianceStoredResult{report, receipt}, nil
	}
	return true, active, nil, nil
}

func nudgeComplianceCommand(ctx context.Context, enrollment string) (nanoEnqueueOutcome, error) {
	req, err := newHTTPRequest(ctx, http.MethodGet, nanomdmApiUrl+"/v1/push/"+url.PathEscape(enrollment), nil)
	if err != nil {
		return nanoEnqueueOutcome{}, err
	}
	req.SetBasicAuth("nanomdm", nanomdmApiKey)
	response, err := mdmHTTPClient.Do(req)
	if err != nil {
		return nanoEnqueueOutcome{}, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nanoEnqueueOutcome{}, fmt.Errorf("MDM push unavailable")
	}
	return detectEnqueueErrors(response)
}

func dispatchComplianceCommands(ctx context.Context) error {
	for n := 0; n < 25; n++ {
		var work complianceDispatch
		err := withDBTransaction(ctx, func(tx sqlExecutor) error {
			err := tx.QueryRow(ctx, `SELECT s.command_uuid,s.device_id,s.generation,d.student_id,c.enrollment_id,c.plist
   FROM ios_compliance_scans s JOIN mdm_commands c ON c.command_uuid=s.command_uuid JOIN devices d ON d.id=s.device_id
   WHERE s.state IN ('prepared','pending','not_now') AND s.retry_at<=now() AND (s.lease_until IS NULL OR s.lease_until<now())
   AND d.removed_at IS NULL AND d.ios_enrollment_generation=s.generation
   ORDER BY s.retry_at LIMIT 1 FOR UPDATE OF s SKIP LOCKED`).Scan(&work.command, &work.device, &work.generation, &work.student, &work.enrollment, &work.body)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE ios_compliance_scans SET lease_until=now()+interval '1 minute',retry_at=now()+interval '15 minutes',attempts=attempts+1 WHERE command_uuid=$1`, work.command)
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if IsDevMode(ctx, work.device) {
			continue
		}
		exists, active, report, err := remoteComplianceResult(ctx, work)
		if errors.Is(err, errInvalidStoredComplianceResult) {
			// NanoMDM has a terminal result, so it will not deliver this command
			// again. Record an unusable-source failure and allow a fresh retry;
			// neither the stored status nor malformed content can prove absence.
			cmd, lookupErr := lookupCommandByUUID(ctx, work.command.String())
			if lookupErr != nil {
				return lookupErr
			}
			if acceptErr := acceptComplianceReportWithReceipt(ctx, cmd, commandReport{CommandUUID: work.command.String(), Status: "InvalidStoredResponse"}, complianceResultReceipt{}); acceptErr != nil {
				return acceptErr
			}
			continue
		}
		if err == nil && report != nil {
			cmd, err := lookupCommandByUUID(ctx, work.command.String())
			if err != nil {
				return err
			}
			if err = acceptComplianceReportWithReceipt(ctx, cmd, report.report, report.receipt); err != nil {
				return err
			}
			continue
		}
		monitored, monitorErr := isStudentInActiveHours(ctx, work.student)
		if monitorErr != nil {
			return monitorErr
		}
		policy, _, policyErr := compliancePolicy(ctx, work.device, time.Now().UTC())
		if policyErr != nil {
			return policyErr
		}
		if !monitored || len(policy) == 0 {
			continue
		}
		var outcome nanoEnqueueOutcome
		if err == nil {
			switch {
			case exists && active:
				outcome, err = nudgeComplianceCommand(ctx, work.enrollment)
			case exists:
				// Remote enrollment reset cleared this command. Do not leave a stale
				// local row blocking the next current check, and do not infer recovery.
				err = complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
					if err := updateCommandState(ctx, work.command, CommandStateFailed, "remote command retired"); err != nil {
						return err
					}
					_, err := tx.Exec(ctx, `UPDATE ios_compliance_scans SET state='failed',response_at=now(),technical_failure=false,lease_until=NULL,retry_at=now() WHERE command_uuid=$1 AND state IN ('prepared','pending','not_now')`, work.command)
					return err
				})
				if err != nil {
					return err
				}
				continue
			default:
				// Persist the attempt time before HTTP; a fast acknowledgement cannot
				// beat either the authoritative command linkage or dispatch timestamp.
				if _, err = dbForContext(ctx).Exec(ctx, `UPDATE ios_compliance_scans SET dispatched_at=COALESCE(dispatched_at,now()) WHERE command_uuid=$1`, work.command); err != nil {
					return err
				}
				outcome, err = nanoEnqueueRaw(ctx, work.enrollment, []byte(work.body))
			}
		}
		// An ambiguous network outcome retains its UUID. The next retry first
		// reads NanoMDM; it never creates a new remote queue entry from a timeout.
		_, updateErr := dbForContext(ctx).Exec(ctx, `UPDATE ios_compliance_scans SET state='pending',technical_failure=technical_failure OR $2,lease_until=NULL WHERE command_uuid=$1 AND state IN ('prepared','pending','not_now')`, work.command, err != nil || outcome.PushError)
		if updateErr != nil {
			return updateErr
		}
	}
	return nil
}
