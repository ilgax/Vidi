package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"howett.net/plist"
)

// ── NanoMDM webhook command-result processing ────────────────────────────────
//
// NanoMDM v0.9.0 (pinned commit 54b9eaf) delivers command results through the
// mdm.Connect topic. The acknowledge_event carries:
//
//	command_uuid  — the CommandUUID parsed from the device's command result
//	status        — the MDM command Status string (Acknowledged / Error /
//	                NotNow / Idle), copied from the plist <Status> key
//	raw_payload   — Base64 of the complete command-report XML plist
//	ids.id        — the NanoMDM enrollment ID
//	udid, enrollment_id — device identifiers
//
// Per the pinned schema (service/webhook/event.go), "status" here is the
// device-reported command status and NOT the HTTP check-in status; distinguish
// the two carefully. The raw payload remains the authoritative source for
// QueryResponses/ProfileList dictionaries.

type acknowledgePayload struct {
	Topic            string          `json:"topic"`
	AcknowledgeEvent acknowledgeInfo `json:"acknowledge_event"`
}

type acknowledgeInfo struct {
	CommandUUID  *string `json:"command_uuid,omitempty"`
	Status       string  `json:"status"`
	RawPayload   string  `json:"raw_payload"`
	EnrollmentID *string `json:"enrollment_id,omitempty"`
	Udid         *string `json:"udid,omitempty"`
	Ids          *struct {
		ID string `json:"id"`
	} `json:"ids,omitempty"`
}

// handleAcknowledge processes a command-and-report-result event. It parses
// the raw plist, correlates it to a tracked command by CommandUUID, and
// persists the outcome. Long-running follow-up reconciliation work is done
// asynchronously so the webhook response stays fast.
func handleAcknowledge(ctx context.Context, payload []byte) error {
	var ack acknowledgePayload
	if err := json.Unmarshal(payload, &ack); err != nil {
		return fmt.Errorf("decode acknowledge event: %w", err)
	}
	if ack.Topic != "mdm.Connect" ||
		(ack.AcknowledgeEvent.CommandUUID == nil && ack.AcknowledgeEvent.RawPayload == "") {
		// Not a command report; nothing to do. The envelope shape is
		// validated by HandleMdmEvent before we get here.
		return nil
	}
	info := ack.AcknowledgeEvent
	report, err := parseCommandReport(info.RawPayload)
	if err != nil {
		slog.Warn("mdm webhook: malformed command report payload", "err", err)
		return fmt.Errorf("parse command report: %w", err)
	}
	uuidStr := report.CommandUUID
	if info.CommandUUID != nil && *info.CommandUUID != "" {
		uuidStr = *info.CommandUUID
	}
	if uuidStr == "" {
		return fmt.Errorf("command result missing command UUID")
	}

	cmd, err := lookupCommandByUUID(ctx, uuidStr)
	if err != nil {
		if err == pgx.ErrNoRows {
			slog.Warn("mdm webhook: command result for unknown command UUID", "command_uuid", uuidStr)
			return nil
		}
		return fmt.Errorf("lookup command for ack: %w", err)
	}

	if report.CommandUUID != "" && report.CommandUUID != uuidStr {
		slog.Warn("mdm webhook: command UUID mismatch in report", "event_uuid", uuidStr, "report_uuid", report.CommandUUID)
		return fmt.Errorf("command UUID mismatch")
	}

	status := info.Status
	if status == "" {
		status = report.Status
	}

	switch status {
	case "Acknowledged":
		if err := completeCommand(ctx, cmd, status, ""); err != nil {
			return err
		}
		// Follow-up work after the command is durably recorded.
		goSafeAck(cmd, report)
		return nil
	case "Error":
		message := firstErrorDescription(report.ErrorChain)
		if message == "" {
			message = "device reported command error"
		}
		if err := failCommand(ctx, cmd, message); err != nil {
			return err
		}
		goSafeAck(cmd, report)
		return nil
	case "NotNow":
		return recordNotNow(ctx, cmd, report)
	default:
		// Idle / unexpected statuses are not success.
		slog.Debug("mdm webhook: unhandled command status", "command_uuid", uuidStr, "status", status)
		return recordNotNow(ctx, cmd, report)
	}
}

// completeCommand marks a command acknowledged and runs the follow-up that
// only makes sense when the device actually applied the command.
func completeCommand(ctx context.Context, cmd mdmCommandRow, status, message string) error {
	if err := updateCommandState(ctx, cmd.CommandUUID, CommandStateAcked, message); err != nil {
		return err
	}
	switch cmd.Purpose {
	case CommandPurposeWebClipInstall:
		if err := setProfileInstalled(ctx, cmd.DeviceID, cmd.ProfileIdentifier, true); err != nil {
			return err
		}
		if _, err := enqueueCommand(ctx, cmd.DeviceID, cmd.EnrollmentID,
			ProfileListCommandPlist(), CommandPurposeProfileList, "",
		); err != nil && err != errCommandDuplicatePending {
			return fmt.Errorf("queue profile verification: %w", err)
		}
		return nil
	case CommandPurposeWebClipRemove:
		return setProfileInstalled(ctx, cmd.DeviceID, cmd.ProfileIdentifier, false)
	default:
		// Inventory and profile-list reporting are handled by the follow-up
		// persistence below; no additional column state changes here.
		return nil
	}
}

// parseCommandReport decodes the Base64 raw payload (a full command-report
// plist) into a typed report.
func parseCommandReport(rawBase64 string) (commandReport, error) {
	var report commandReport
	if rawBase64 == "" {
		return report, fmt.Errorf("empty raw payload")
	}
	rawXML, err := base64.StdEncoding.DecodeString(rawBase64)
	if err != nil {
		return report, fmt.Errorf("base64 decode raw payload: %w", err)
	}
	if err := plistUnmarshal(rawXML, &report); err != nil {
		return report, fmt.Errorf("decode command report plist: %w", err)
	}
	if report.Status == "" {
		return report, fmt.Errorf("command report missing Status")
	}
	return report, nil
}

// failCommand records a device-reported Error state.
func failCommand(ctx context.Context, cmd mdmCommandRow, message string) error {
	return updateCommandState(ctx, cmd.CommandUUID, CommandStateFailed, message)
}

// recordNotNow persists a NotNow (or unrecognized) status without treating it
// as success. The command stays in-flight so a later retry can re-enqueue it
// when no equivalent is pending.
func recordNotNow(ctx context.Context, cmd mdmCommandRow, _ commandReport) error {
	return updateCommandState(ctx, cmd.CommandUUID, CommandStateNotNow, "device busy (NotNow)")
}

// commandReport is the parsed structure of a device command-result plist.
type commandReport struct {
	CommandUUID    string
	RequestType    string
	Status         string
	ErrorChain     []reportedError
	QueryResponses map[string]interface{}
	// Apple's ProfileList command result uses the plural "Profiles" key.
	Profiles      []reportedProfile `plist:"Profiles"`
	InstalledApps []reportedApp     `plist:"InstalledApplicationList"`
}

type reportedError struct {
	ErrorCode            int    `plist:"ErrorCode"`
	ErrorDomain          string `plist:"ErrorDomain"`
	LocalizedDescription string `plist:"LocalizedDescription"`
	USEnglishDescription string `plist:"USEnglishDescription"`
}

type reportedProfile struct {
	Identifier  string `plist:"ProfileIdentifier"`
	DisplayName string `plist:"ProfileDisplayName"`
	Version     int64  `plist:"ProfileVersion,omitempty"`
}

type reportedApp struct {
	Identifier   string `plist:"Identifier"`
	Name         string `plist:"Name"`
	ShortVersion string `plist:"ShortVersion"`
	Version      string `plist:"Version"`
}

func plistUnmarshal(raw []byte, out any) error {
	dec := plist.NewDecoder(bytes.NewReader(raw))
	return dec.Decode(out)
}

// firstErrorDescription extracts the best user-presentable error description
// from the ErrorChain, which Apple's devices embed only in Error reports.
func firstErrorDescription(chain []reportedError) string {
	for _, err := range chain {
		if err.LocalizedDescription != "" {
			return err.LocalizedDescription
		}
		if err.USEnglishDescription != "" {
			return err.USEnglishDescription
		}
	}
	return ""
}

// ── Post-ack follow-up (persist inventories, reconcile profiles) ─────────────

// goSafeAck runs ackFollowUp in a short-lived background context. The webhook
// handler never blocks on reconciliation; a dropped follow-up only delays
// inventory refresh and never loses the already-persisted command outcome.
// The database handle is captured before dispatch (V121) so request teardown
// cannot redirect the goroutine to a different pool.
func goSafeAck(cmd mdmCommandRow, report commandReport) {
	pool := db.Pool
	SafeGo(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := ackFollowUpWithDB(ctx, pool, cmd, report); err != nil {
			slog.Warn("mdm webhook: ack follow-up failed", "command_uuid", cmd.CommandUUID, "err", err)
		}
	})
}

// ackFollowUpWithDB is the pool-captured variant used by the async follow-up.
func ackFollowUpWithDB(ctx context.Context, pool db.DB, cmd mdmCommandRow, report commandReport) error {
	if pool == nil {
		return fmt.Errorf("database pool is unavailable")
	}
	return ackFollowUp(withDBPool(ctx, pool), cmd, report)
}

// ackFollowUp persists whatever inventory the acknowledged command produced
// and then re-evaluates Vidi's desired profile state for the device.
func ackFollowUp(ctx context.Context, cmd mdmCommandRow, report commandReport) error {
	switch report.RequestType {
	case "DeviceInformation":
		values := report.QueryResponses
		if len(values) < 1 {
			// Apple occasionally nests query results under a single key set;
			// the flat map is the common shape and covers our requested fields.
			values = report.QueryResponses
		}
		if len(values) < 1 {
			return nil
		}
		return persistDeviceInventory(ctx, cmd.DeviceID, values)
	case "InstalledApplicationList":
		return replaceInstalledApps(ctx, cmd.DeviceID, report.InstalledApps)
	case "ProfileList":
		if err := persistProfilesFromReport(ctx, cmd.DeviceID, report.Profiles); err != nil {
			return err
		}
		if err := reconcileDesiredProfilesAfterReport(ctx, cmd.DeviceID); err != nil {
			slog.Warn("mdm webhook: profile reconciliation failed", "device_id", cmd.DeviceID, "err", err)
		}
		if err := reconcileRepairJob(ctx, cmd.DeviceID); err != nil {
			slog.Warn("mdm webhook: repair job reconciliation failed", "device_id", cmd.DeviceID, "err", err)
		}
		return nil
	default:
		return nil
	}
}

// persistProfilesFromReport diffs the reported profile list against the
// stored rows and updates presence only. It deliberately does not claim that
// presence proves any DNS payload is actively enforced — that separation is
// documented on the repair/health path.
func persistProfilesFromReport(ctx context.Context, deviceID uuid.UUID, profiles []reportedProfile) error {
	seen := make(map[string]bool, len(profiles))
	for _, p := range profiles {
		if p.Identifier == "" {
			continue
		}
		seen[p.Identifier] = true
		if err := upsertReportedProfile(ctx, deviceID, p); err != nil {
			return err
		}
	}
	// Anything tracked but absent from the latest report is treated as removed.
	rows, err := dbForContext(ctx).Query(ctx,
		`SELECT identifier FROM mdm_profiles WHERE device_id = $1 AND installed = true`, deviceID,
	)
	if err != nil {
		return err
	}
	var tracked []string
	for rows.Next() {
		var identifier string
		if err := rows.Scan(&identifier); err != nil {
			rows.Close()
			return err
		}
		if !seen[identifier] {
			tracked = append(tracked, identifier)
		}
	}
	rows.Close()
	for _, identifier := range tracked {
		if err := setProfileInstalled(ctx, deviceID, identifier, false); err != nil {
			return err
		}
	}
	return nil
}

func upsertReportedProfile(ctx context.Context, deviceID uuid.UUID, p reportedProfile) error {
	_, err := dbForContext(ctx).Exec(ctx,
		`INSERT INTO mdm_profiles (device_id, identifier, display_name, version, installed, installed_at)
		 VALUES ($1, $2, $3, $4, true, now())
		 ON CONFLICT (device_id, identifier) DO UPDATE
		 SET display_name = COALESCE(NULLIF(EXCLUDED.display_name, ''), mdm_profiles.display_name),
		     version = EXCLUDED.version,
		     installed = true,
		     installed_at = COALESCE(mdm_profiles.installed_at, now()),
		     removed_at = NULL`,
		deviceID, p.Identifier, p.DisplayName, p.Version,
	)
	if err != nil {
		return fmt.Errorf("upsert reported profile: %w", err)
	}
	return nil
}

func setProfileInstalled(ctx context.Context, deviceID uuid.UUID, identifier string, installed bool) error {
	_, err := dbForContext(ctx).Exec(ctx,
		`INSERT INTO mdm_profiles (device_id, identifier, installed, installed_at)
		 VALUES ($1, $2, $3, CASE WHEN $3 THEN now() END)
		 ON CONFLICT (device_id, identifier) DO UPDATE
		 SET installed = EXCLUDED.installed,
		     installed_at = CASE WHEN EXCLUDED.installed THEN now() ELSE mdm_profiles.installed_at END,
		     removed_at = CASE WHEN EXCLUDED.installed THEN NULL ELSE now() END`,
		deviceID, identifier, installed,
	)
	if err != nil {
		return fmt.Errorf("set profile installed state: %w", err)
	}
	return nil
}
