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
func handleAcknowledge(ctx context.Context, payload []byte, enrollmentID string) error {
	var ack acknowledgePayload
	if err := json.Unmarshal(payload, &ack); err != nil {
		return fmt.Errorf("decode acknowledge event: %w", err)
	}
	if ack.Topic != "mdm.Connect" || !hasMeaningfulCommandUUID(ack.AcknowledgeEvent.CommandUUID) {
		// Not a command report; nothing to do. The envelope shape is
		// validated by HandleMdmEvent before we get here.
		return nil
	}
	info := ack.AcknowledgeEvent
	reportedEnrollmentID := ""
	if info.Ids != nil {
		reportedEnrollmentID = info.Ids.ID
	}
	if reportedEnrollmentID == "" && info.EnrollmentID != nil {
		reportedEnrollmentID = *info.EnrollmentID
	}
	if reportedEnrollmentID == "" && info.Udid != nil {
		reportedEnrollmentID = *info.Udid
	}
	if reportedEnrollmentID != "" && normalizeNanoEnrollmentID(enrollmentID) != normalizeNanoEnrollmentID(reportedEnrollmentID) {
		return fmt.Errorf("command result enrollment identity mismatch")
	}
	if reportedEnrollmentID == "" {
		return fmt.Errorf("command result missing enrollment identity")
	}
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
	if normalizeNanoEnrollmentID(reportedEnrollmentID) != normalizeNanoEnrollmentID(cmd.EnrollmentID) {
		slog.Warn("mdm webhook: command result enrollment mismatch", "command_uuid", uuidStr)
		return fmt.Errorf("command result enrollment identity mismatch")
	}

	if report.CommandUUID != "" && report.CommandUUID != uuidStr {
		slog.Warn("mdm webhook: command UUID mismatch in report", "event_uuid", uuidStr, "report_uuid", report.CommandUUID)
		return fmt.Errorf("command UUID mismatch")
	}

	// Device-supplied error descriptions may echo private profile material.
	if cmd.Purpose == relayPurpose && cmd.RequestType == "InstallProfile" {
		report.ErrorChain = nil
	}
	status := report.Status
	if info.Status != "" && info.Status != status {
		return fmt.Errorf("command status mismatch between webhook and report")
	}
	slog.Info("MDM command report received", "service", "core", "event_type", "mdm.command_report", "device_id", cmd.DeviceID, "command_uuid", cmd.CommandUUID, "request_type", cmd.RequestType, "status", status)
	if cmd.Purpose == remediationPurpose {
		return acceptRemediationReport(ctx, cmd, report)
	}
	if cmd.Purpose == CommandPurposeIOSAppCompliance {
		return acceptComplianceReport(ctx, cmd, report)
	}
	if cmd.RequestType == "ProfileList" {
		return acceptProfileInventory(ctx, cmd, report)
	}
	if status == "Acknowledged" {
		if err := validateCommandReport(cmd.RequestType, report); err != nil {
			return err
		}
	}

	switch status {
	case "Acknowledged":
		if (cmd.RequestType == "InstalledApplicationList" && cmd.Purpose == CommandPurposeInstalledAppList) || cmd.RequestType == "DeviceInformation" {
			return acceptOperationInventory(ctx, cmd, report)
		}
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
		return nil
	case "CommandFormatError":
		message := firstErrorDescription(report.ErrorChain)
		if message == "" {
			message = "device reported command format error"
		}
		return failCommand(ctx, cmd, message)
	case "NotNow":
		return recordNotNow(ctx, cmd, report)
	case "Idle":
		return failCommand(ctx, cmd, "device reported Idle without a command result")
	default:
		// Unknown statuses are terminal failures, not NotNow. Keeping them out
		// of the pending set avoids infinite duplicate suppression.
		slog.Warn("mdm webhook: unknown command status", "command_uuid", uuidStr, "status", status)
		return failCommand(ctx, cmd, fmt.Sprintf("unknown device command status %q", status))
	}
}

// completeCommand marks a command acknowledged and runs the follow-up that
// only makes sense when the device actually applied the command.
func completeCommand(ctx context.Context, cmd mdmCommandRow, status, message string) error {
	if err := updateCommandState(ctx, cmd.CommandUUID, CommandStateAcked, message); err != nil {
		return err
	}
	// The database trigger scrubs encrypted Relay bodies and activates the
	// acknowledged dedicated identity atomically with this state transition.
	// Inventory and profile-list reporting are handled by the follow-up
	// persistence below; no additional column state changes here.
	return nil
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
	var root map[string]any
	if err := plistUnmarshal(rawXML, &root); err != nil {
		return report, fmt.Errorf("decode command report keys: %w", err)
	}
	_, report.QueryResponsesPresent = root["QueryResponses"]
	_, report.ProfileListPresent = root["ProfileList"]
	_, report.InstalledAppsPresent = root["InstalledApplicationList"]
	if apps, ok := root["InstalledApplicationList"].([]any); ok {
		for i, item := range apps {
			if i >= len(report.InstalledApps) {
				break
			}
			if app, ok := item.(map[string]any); ok {
				_, report.InstalledApps[i].InstallingKnown = app["Installing"].(bool)
			}
		}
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

// recordNotNow persists a device-reported NotNow without treating it as
// success. The command stays in-flight so a later retry can re-enqueue it when
// no equivalent is pending.
func recordNotNow(ctx context.Context, cmd mdmCommandRow, _ commandReport) error {
	return updateCommandState(ctx, cmd.CommandUUID, CommandStateNotNow, "device busy (NotNow)")
}

func validateCommandReport(requestType string, report commandReport) error {
	switch requestType {
	case "DeviceInformation":
		if !report.QueryResponsesPresent {
			return fmt.Errorf("DeviceInformation report missing QueryResponses")
		}
	case "ProfileList":
		if !report.ProfileListPresent {
			return fmt.Errorf("ProfileList report missing ProfileList")
		}
		seen := map[string]bool{}
		for index, profile := range report.ProfileList {
			if seen[profile.Identifier] {
				return fmt.Errorf("duplicate ProfileList identifier")
			}
			seen[profile.Identifier] = true
			if profile.Identifier == "" || profile.UUID == "" {
				return fmt.Errorf("ProfileList entry %d is missing PayloadIdentifier or PayloadUUID", index)
			}
		}
	case "InstalledApplicationList":
		if !report.InstalledAppsPresent {
			return fmt.Errorf("InstalledApplicationList report missing InstalledApplicationList")
		}
	}
	return nil
}

// commandReport is the parsed structure of a device command-result plist.
type commandReport struct {
	Identifier  string `plist:"Identifier"`
	State       string `plist:"State"`
	ManagedApps map[string]struct {
		Status string `plist:"Status"`
	} `plist:"ManagedApplicationList"`
	EnrollmentID          string
	UDID                  string
	CommandUUID           string
	Status                string
	ErrorChain            []reportedError
	QueryResponses        map[string]any
	QueryResponsesPresent bool
	ProfileListPresent    bool
	InstalledAppsPresent  bool
	ProfileList           []reportedProfile `plist:"ProfileList"`
	InstalledApps         []reportedApp     `plist:"InstalledApplicationList"`
}

type reportedError struct {
	ErrorCode            int    `plist:"ErrorCode"`
	ErrorDomain          string `plist:"ErrorDomain"`
	LocalizedDescription string `plist:"LocalizedDescription"`
	USEnglishDescription string `plist:"USEnglishDescription"`
}

type reportedProfile struct {
	Content            []profilePayloadMetadata `plist:"PayloadContent"`
	Encrypted          bool                     `plist:"IsEncrypted"`
	SignerCertificates [][]byte                 `plist:"SignerCertificates"`
	Identifier         string                   `plist:"PayloadIdentifier"`
	DisplayName        string                   `plist:"PayloadDisplayName"`
	UUID               string                   `plist:"PayloadUUID"`
	Version            *int64                   `plist:"PayloadVersion,omitempty"`
}

type reportedApp struct {
	InstallingKnown       bool   `plist:"-"`
	AppStoreVendable      *bool  `plist:"AppStoreVendable"`
	DistributorIdentifier string `plist:"DistributorIdentifier"`
	AdHocCodeSigned       bool   `plist:"AdHocCodeSigned"`
	BetaApp               bool   `plist:"BetaApp"`
	Installing            bool   `plist:"Installing"`
	Identifier            string `plist:"Identifier"`
	Name                  string `plist:"Name"`
	ShortVersion          string `plist:"ShortVersion"`
	Version               string `plist:"Version"`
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

func commandErrorMessageToMessage(message *string, fallback string) string {
	if message == nil || *message == "" {
		return fallback
	}
	return *message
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
// and then re-evaluates the device's installed-profile state.
func ackFollowUp(ctx context.Context, cmd mdmCommandRow, report commandReport) error {
	if cmd.Purpose == CommandPurposeIOSAppCompliance || cmd.Purpose == remediationPurpose {
		return fmt.Errorf("compliance evidence requires durable source processing")
	}
	switch cmd.RequestType {
	case "DeviceInformation":
		values := report.QueryResponses
		if err := persistDeviceInventory(ctx, cmd.DeviceID, values); err != nil {
			return err
		}
		if err := reconcileRelayDevice(ctx, cmd.DeviceID); err != nil {
			slog.Warn("Relay reconciliation pending", "device_id", cmd.DeviceID)
		}
		return nil
	case "InstallProfile", "RemoveProfile":
		if cmd.ProfileIdentifier == "com.vidi.ios.relay" {
			RecordBlackbox(ctx, cmd.DeviceID, "management", "relay.profile_acknowledged", "info", map[string]any{"request_type": cmd.RequestType, "command_uuid": cmd.CommandUUID.String()})
			enrollment, err := enrollmentIDForDevice(ctx, cmd.DeviceID)
			if err == nil {
				_, _ = enqueueCommand(ctx, cmd.DeviceID, enrollment, ProfileListCommandPlist(), CommandPurposeProfileList, "")
			}
		}
		return nil
	case "InstalledApplicationList":
		if cmd.Purpose == CommandPurposeAppHistory {
			return acceptAppHistorySnapshot(ctx, cmd.DeviceID, report.InstalledApps)
		}
		return replaceInstalledApps(ctx, cmd.DeviceID, report.InstalledApps)
	case "ProfileList":
		return acceptProfileInventory(ctx, cmd, report)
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
		if err := setProfileInstalled(ctx, deviceID, identifier, false, 0); err != nil {
			return err
		}
	}
	if _, err := dbForContext(ctx).Exec(ctx,
		`INSERT INTO mdm_profile_list_inventory (device_id, captured_at)
		 VALUES ($1, now())
		 ON CONFLICT (device_id) DO UPDATE SET captured_at = EXCLUDED.captured_at`,
		deviceID,
	); err != nil {
		return fmt.Errorf("record ProfileList inventory timestamp: %w", err)
	}
	return nil
}

func upsertReportedProfile(ctx context.Context, deviceID uuid.UUID, p reportedProfile) error {
	var displayName any = p.DisplayName
	if p.DisplayName == "" {
		displayName = nil
	}
	var observedVersion any
	if p.Version != nil {
		observedVersion = *p.Version
	}
	_, err := dbForContext(ctx).Exec(ctx,
		`INSERT INTO mdm_profiles
		 (device_id, identifier, display_name, observed_payload_identifier, observed_payload_uuid, observed_payload_version, installed, installed_at, last_profile_list_at)
		 VALUES ($1, $2, $3, $2, $4, $5, true, now(), now())
		 ON CONFLICT (device_id, identifier) DO UPDATE
		 SET display_name = COALESCE(NULLIF(EXCLUDED.display_name, ''), mdm_profiles.display_name),
		     observed_payload_identifier = EXCLUDED.observed_payload_identifier,
		     observed_payload_uuid = EXCLUDED.observed_payload_uuid,
		     observed_payload_version = EXCLUDED.observed_payload_version,
		     installed = true,
		     installed_at = COALESCE(mdm_profiles.installed_at, now()),
		     last_profile_list_at = now(),
		     removed_at = NULL`,
		deviceID, p.Identifier, displayName, p.UUID, observedVersion,
	)
	if err != nil {
		return fmt.Errorf("upsert reported profile: %w", err)
	}
	return nil
}

func setProfileInstalled(ctx context.Context, deviceID uuid.UUID, identifier string, installed bool, desiredRevision int64) error {
	_, err := dbForContext(ctx).Exec(ctx,
		`INSERT INTO mdm_profiles (device_id, identifier, installed, desired_revision, installed_at)
		 VALUES ($1, $2, $3, CASE WHEN $3 THEN $4 ELSE 0 END, CASE WHEN $3 THEN now() END)
		 ON CONFLICT (device_id, identifier) DO UPDATE
		 SET installed = EXCLUDED.installed,
		     desired_revision = CASE WHEN EXCLUDED.installed THEN EXCLUDED.desired_revision ELSE 0 END,
		     observed_payload_identifier = CASE WHEN EXCLUDED.installed THEN NULL ELSE mdm_profiles.observed_payload_identifier END,
		     observed_payload_uuid = CASE WHEN EXCLUDED.installed THEN NULL ELSE mdm_profiles.observed_payload_uuid END,
		     observed_payload_version = CASE WHEN EXCLUDED.installed THEN NULL ELSE mdm_profiles.observed_payload_version END,
		     installed_at = CASE WHEN EXCLUDED.installed THEN now() ELSE mdm_profiles.installed_at END,
		     removed_at = CASE WHEN EXCLUDED.installed THEN NULL ELSE now() END`,
		deviceID, identifier, installed, desiredRevision,
	)
	if err != nil {
		return fmt.Errorf("set profile installed state: %w", err)
	}
	return nil
}
