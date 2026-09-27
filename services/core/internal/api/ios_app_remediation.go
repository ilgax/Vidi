package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const remediationPurpose = "ios:AppRemediation"
const remediationEvidenceWindow = 2 * time.Minute
const remediationMarker = "<!--vidi-app-remediation-v1-->"

// A projection contains only bounded server-owned state, never device payloads.
type IOSAppRemediation struct {
	ID                 uuid.UUID  `json:"id"`
	State              string     `json:"state"`
	RejectionCount     int        `json:"rejection_count"`
	Exhausted          bool       `json:"automatic_attempts_exhausted"`
	Manual             bool       `json:"manual_attempt"`
	NextRetryAt        *time.Time `json:"next_retry_at,omitempty"`
	ConfirmationAt     *time.Time `json:"-"`
	LastManagedState   string     `json:"last_managed_state,omitempty"`
	Reason             string     `json:"reason,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	RetryAvailable     bool       `json:"retry_available"`
	Device, Generation uuid.UUID  `json:"-"`
	Bundle             string     `json:"-"`
	Command            *uuid.UUID `json:"-"`
}

const remediationColumns = `id,device_id,generation,bundle_id,state,rejection_count,automatic_attempts_exhausted,manual_attempt,next_retry_at,confirmation_at,last_managed_state,reason,completed_at,current_command_uuid`

func scanRemediation(row interface{ Scan(...any) error }) (r IOSAppRemediation, err error) {
	err = row.Scan(&r.ID, &r.Device, &r.Generation, &r.Bundle, &r.State, &r.RejectionCount, &r.Exhausted, &r.Manual, &r.NextRetryAt, &r.ConfirmationAt, &r.LastManagedState, &r.Reason, &r.CompletedAt, &r.Command)
	return
}

func remediationEnabled(global, override string) bool {
	if override == "enabled" {
		return true
	}
	if override == "disabled" {
		return false
	}
	return override == "inherit" && global == "enabled"
}

func remediationGate(ctx context.Context, device uuid.UUID) (bool, error) {
	var global, override string
	err := dbForContext(ctx).QueryRow(ctx, `SELECT COALESCE((SELECT value #>> '{}' FROM system_settings WHERE key='ios_app_remediation'),'disabled'),COALESCE((SELECT runtime_override FROM ios_app_remediation_devices WHERE device_id=$1),'inherit')`, device).Scan(&global, &override)
	return remediationEnabled(global, override), err
}

func remediationAlwaysBlock(ctx context.Context, device uuid.UUID, bundle string) (bool, error) {
	policy, err := appBlockPolicyForDevice(ctx, device)
	if err != nil {
		return false, err
	}
	for _, app := range policy.Apps {
		if app.PackageName == bundle {
			return app.AlwaysBlock, nil
		}
	}
	return false, nil
}

func remediationEligibility(bundle string, app reportedApp) string {
	if strings.HasPrefix(strings.ToLower(bundle), "com.apple.") {
		return "system_app"
	}
	if app.Identifier != bundle {
		return "app_disappeared"
	}
	if !app.InstallingKnown {
		return "unknown_installation_state"
	}
	if app.Installing {
		return "installing"
	}
	if app.AppStoreVendable == nil || !*app.AppStoreVendable {
		return "not_app_store_vendable"
	}
	if app.DistributorIdentifier != "" || app.AdHocCodeSigned || app.BetaApp {
		return "unsupported_distribution"
	}
	return ""
}

func remediationFresh(at *time.Time, now time.Time) bool {
	return at != nil && !at.After(now) && now.Before(at.Add(remediationEvidenceWindow))
}

// Apple application.install.yaml: ChangeManagementState is iOS 9+, while
// InstallAsManaged is macOS-only. Attributes.Removable is iOS 14+. Identifier
// is deliberately the sole app selector; never use an App Store ID/manifest.
func remediationCommand(kind, bundle, osVersion string) ([]byte, error) {
	valid, err := appBlockIdentifier(appBlockIOS, bundle)
	if err != nil || valid != bundle {
		return nil, fmt.Errorf("invalid remediation bundle")
	}
	var body []byte
	switch kind {
	case "confirm", "removal_confirm", "verify":
		body, err = IOSAppComplianceCommandPlist([]string{bundle})
		if err != nil {
			return nil, err
		}
	case "status":
		body = commandPlist("ManagedApplicationList", "<key>Identifiers</key><array><string>"+plistEscape(bundle)+"</string></array>")
	case "takeover":
		if strings.HasPrefix(strings.ToLower(bundle), "com.apple.") {
			return nil, fmt.Errorf("system app remediation prohibited")
		}
		if iosMajorVersion(osVersion) < 14 {
			return nil, fmt.Errorf("unsupported remediation OS")
		}
		body = commandPlist("InstallApplication", "<key>Identifier</key><string>"+plistEscape(bundle)+"</string><key>ChangeManagementState</key><string>Managed</string><key>Attributes</key><dict><key>Removable</key><false/></dict>")
	case "remove":
		body = commandPlist("RemoveApplication", "<key>Identifier</key><string>"+plistEscape(bundle)+"</string>")
	default:
		return nil, fmt.Errorf("invalid remediation command kind")
	}
	// The adapter strips no Apple keys: the marker is an XML comment. Destructive
	// commands must pass a live Core authorization immediately before delivery.
	return []byte(strings.Replace(string(body), "?>", "?>\n"+remediationMarker, 1)), nil
}

func iosMajorVersion(version string) int {
	var major int
	_, _ = fmt.Sscanf(version, "%d", &major)
	return major
}

func prepareRemediationCommand(ctx context.Context, tx sqlExecutor, r *IOSAppRemediation, kind string) error {
	var enrollment, osVersion string
	if err := tx.QueryRow(ctx, `SELECT udid,COALESCE(os_version,'') FROM devices WHERE id=$1`, r.Device).Scan(&enrollment, &osVersion); err != nil {
		return err
	}
	body, err := remediationCommand(kind, r.Bundle, osVersion)
	if err != nil {
		return cancelRemediation(ctx, tx, *r, "unsupported_os")
	}
	command := uuid.New()
	body = replaceCommandUUID(body, command.String())
	if _, err = insertQueuedCommandWithExecutor(ctx, tx, r.Device, enrollment, command, body, remediationPurpose, ""); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO ios_app_remediation_commands(command_uuid,episode_id,kind) VALUES($1,$2,$3)`, command, r.ID, kind); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE ios_app_remediations SET current_command_uuid=$2,
 confirmation_command_uuid=CASE WHEN $3 IN ('confirm','removal_confirm') THEN $2 ELSE confirmation_command_uuid END,
 takeover_command_uuid=CASE WHEN $3='takeover' THEN $2 ELSE takeover_command_uuid END,
 removal_command_uuid=CASE WHEN $3='remove' THEN $2 ELSE removal_command_uuid END,
 state=CASE $3 WHEN 'confirm' THEN 'confirming' WHEN 'takeover' THEN 'management_requested' WHEN 'remove' THEN 'removal_requested' WHEN 'verify' THEN 'verifying_removal' ELSE state END,
 reconcile_at=now(),updated_at=now() WHERE id=$1`, r.ID, command, kind)
	if err != nil {
		return err
	}
	return refreshRemediationIncident(ctx, *r)
}

func cancelRemediation(ctx context.Context, tx sqlExecutor, r IOSAppRemediation, reason string) error {
	_, err := tx.Exec(ctx, `UPDATE ios_app_remediations SET state='canceled',reason=$2,canceled_at=now(),completed_at=now(),next_retry_at=NULL,updated_at=now() WHERE id=$1 AND completed_at IS NULL`, r.ID, reason)
	if err != nil {
		return err
	}
	if r.Command != nil {
		if _, err = tx.Exec(ctx, `UPDATE ios_app_remediation_commands SET retired_at=COALESCE(retired_at,now()) WHERE command_uuid=$1`, r.Command); err != nil {
			return err
		}
		if err = updateCommandState(ctx, *r.Command, CommandStateFailed, "remediation_canceled"); err != nil {
			return err
		}
	}
	return refreshRemediationIncident(ctx, r)
}

// Device before episode is the lock order everywhere (including manual retry and
// delivery). Policy writes bump the same device row in their transaction.
func lockRemediation(ctx context.Context, tx sqlExecutor, id uuid.UUID) (IOSAppRemediation, bool, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('ios-app-remediation-runtime',0))`); err != nil {
		return IOSAppRemediation{}, false, err
	}
	var device uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT device_id FROM ios_app_remediations WHERE id=$1`, id).Scan(&device); err != nil {
		return IOSAppRemediation{}, false, err
	}
	var generation uuid.UUID
	var active bool
	if err := tx.QueryRow(ctx, `SELECT d.ios_enrollment_generation,d.removed_at IS NULL AND u.is_active AND d.platform='ios' AND d.management_ready_at IS NOT NULL FROM devices d JOIN users u ON u.id=d.student_id WHERE d.id=$1 FOR UPDATE OF d`, device).Scan(&generation, &active); err != nil {
		return IOSAppRemediation{}, false, err
	}
	r, err := scanRemediation(tx.QueryRow(ctx, `SELECT `+remediationColumns+` FROM ios_app_remediations WHERE id=$1 FOR UPDATE`, id))
	return r, active && r.Generation == generation, err
}

func remediationAllowed(ctx context.Context, tx sqlExecutor, r IOSAppRemediation, current bool) (bool, error) {
	if r.CompletedAt != nil {
		return false, nil
	}
	if !current {
		return false, cancelRemediation(ctx, tx, r, "enrollment_ended")
	}
	var visibility string
	if err := tx.QueryRow(ctx, `SELECT visibility FROM ios_compliance_enrollments WHERE device_id=$1 AND generation=$2`, r.Device, r.Generation).Scan(&visibility); err != nil {
		return false, err
	}
	if visibility != "device" {
		return false, cancelRemediation(ctx, tx, r, "limited_visibility")
	}
	always, err := remediationAlwaysBlock(ctx, r.Device, r.Bundle)
	if err != nil {
		return false, err
	}
	if !always {
		return false, cancelRemediation(ctx, tx, r, "restriction_removed")
	}
	enabled, err := remediationGate(ctx, r.Device)
	if err != nil {
		return false, err
	}
	if !enabled || IsDevMode(ctx, r.Device) {
		return false, nil
	}
	maintenance, err := IsMaintenanceMode(ctx)
	return !maintenance, err
}

func runRemediationPass(ctx context.Context) error {
	// Reuse the filtered compliance projection as the only episode source. A
	// completed episode needs a later observation before a new episode can start.
	rows, err := dbForContext(ctx).Query(ctx, `SELECT a.device_id,a.generation,a.bundle_id FROM ios_compliance_apps a JOIN devices d ON d.id=a.device_id AND d.ios_enrollment_generation=a.generation
 WHERE a.applies AND a.observation='present' AND d.removed_at IS NULL
 AND COALESCE((SELECT NULLIF(runtime_override,'inherit') FROM ios_app_remediation_devices WHERE device_id=d.id),(SELECT value #>> '{}' FROM system_settings WHERE key='ios_app_remediation'),'disabled')='enabled'
 AND EXISTS(SELECT 1 FROM app_block_rules b WHERE b.platform='ios' AND b.package_name=a.bundle_id AND b.rule_type='always_block' AND b.mode='configured'
 AND (b.device_id=d.id OR (b.student_id=d.student_id AND b.device_id IS NULL) OR (b.student_id IS NULL AND b.device_id IS NULL)))
 AND NOT EXISTS(SELECT 1 FROM ios_app_remediations r WHERE r.device_id=a.device_id AND r.generation=a.generation AND r.bundle_id=a.bundle_id AND (r.completed_at IS NULL OR r.completed_at>=a.observed_at OR (r.state='canceled' AND a.first_detected_at<=r.started_at AND EXISTS(SELECT 1 FROM ios_app_remediation_commands c WHERE c.episode_id=r.id AND c.kind='takeover' AND c.delivered_at IS NOT NULL)))) ORDER BY a.observed_at DESC LIMIT 100`)
	if err != nil {
		return err
	}
	type candidate struct {
		device, generation uuid.UUID
		bundle             string
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.device, &c.generation, &c.bundle); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range candidates {
		err = complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('ios-app-remediation-runtime',0))`); err != nil {
				return err
			}
			var current bool
			if err := tx.QueryRow(ctx, `SELECT ios_enrollment_generation=$2 AND removed_at IS NULL FROM devices WHERE id=$1 FOR UPDATE`, c.device, c.generation).Scan(&current); err != nil {
				return err
			}
			if !current {
				return nil
			}
			always, err := remediationAlwaysBlock(ctx, c.device, c.bundle)
			if err != nil || !always {
				return err
			}
			enabled, err := remediationGate(ctx, c.device)
			if err != nil || !enabled || IsDevMode(ctx, c.device) {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO ios_app_remediations(id,device_id,generation,bundle_id)
 SELECT $1,$2,$3,$4 WHERE EXISTS(SELECT 1 FROM ios_compliance_apps a WHERE a.device_id=$2 AND a.generation=$3 AND a.bundle_id=$4 AND a.applies AND a.observation='present' AND NOT EXISTS(SELECT 1 FROM ios_app_remediations r WHERE r.device_id=a.device_id AND r.generation=a.generation AND r.bundle_id=a.bundle_id AND (r.completed_at IS NULL OR r.completed_at>=a.observed_at OR (r.state='canceled' AND a.first_detected_at<=r.started_at AND EXISTS(SELECT 1 FROM ios_app_remediation_commands c WHERE c.episode_id=r.id AND c.kind='takeover' AND c.delivered_at IS NOT NULL))))) ON CONFLICT DO NOTHING`, uuid.New(), c.device, c.generation, c.bundle)
			return err
		})
		if err != nil {
			return err
		}
	}
	rows, err = dbForContext(ctx).Query(ctx, `SELECT id FROM ios_app_remediations WHERE completed_at IS NULL AND reconcile_at<=now() ORDER BY reconcile_at LIMIT 50`)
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
		if err = reconcileRemediation(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func reconcileRemediation(ctx context.Context, id uuid.UUID) error {
	return complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		r, current, err := lockRemediation(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE ios_app_remediations SET reconcile_at=now()+interval '30 seconds' WHERE id=$1`, id); err != nil {
			return err
		}
		allowed, err := remediationAllowed(ctx, tx, r, current)
		if err != nil || !allowed {
			return err
		}
		if oneOf(r.State, "confirming", "confirmed", "rejected", "exhausted") {
			absent, err := remediationKnownAbsent(ctx, r)
			if err != nil {
				return err
			}
			if absent {
				return cancelRemediation(ctx, tx, r, "app_disappeared")
			}
		}
		if r.Command != nil {
			return dispatchRemediationCommand(ctx, tx, r)
		}
		switch r.State {
		case "confirming":
			if strings.HasPrefix(strings.ToLower(r.Bundle), "com.apple.") {
				return cancelRemediation(ctx, tx, r, "system_app")
			}
			return prepareRemediationCommand(ctx, tx, &r, "confirm")
		case "confirmed":
			if !remediationFresh(r.ConfirmationAt, time.Now().UTC()) {
				return prepareRemediationCommand(ctx, tx, &r, "confirm")
			}
			return prepareRemediationCommand(ctx, tx, &r, "takeover")
		case "awaiting_user":
			return prepareRemediationCommand(ctx, tx, &r, "status")
		case "managed":
			return prepareRemediationCommand(ctx, tx, &r, "removal_confirm")
		case "removal_ready":
			if !remediationFresh(r.ConfirmationAt, time.Now().UTC()) {
				return prepareRemediationCommand(ctx, tx, &r, "removal_confirm")
			}
			return prepareRemediationCommand(ctx, tx, &r, "remove")
		case "verifying_removal":
			return prepareRemediationCommand(ctx, tx, &r, "verify")
		case "rejected":
			if !r.Exhausted && r.NextRetryAt != nil && !time.Now().Before(*r.NextRetryAt) {
				return prepareRemediationCommand(ctx, tx, &r, "confirm")
			}
		}
		return nil
	})
}

func loadRemediationProjection(ctx context.Context, device, generation uuid.UUID, bundle string) (*IOSAppRemediation, error) {
	r, err := scanRemediation(dbForContext(ctx).QueryRow(ctx, `SELECT `+remediationColumns+` FROM ios_app_remediations WHERE device_id=$1 AND generation=$2 AND bundle_id=$3 ORDER BY started_at DESC LIMIT 1`, device, generation, bundle))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	enabled, err := remediationGate(ctx, device)
	if err != nil {
		return nil, err
	}
	always, err := remediationAlwaysBlock(ctx, device, bundle)
	if err != nil {
		return nil, err
	}
	r.RetryAvailable = enabled && always && r.Exhausted && oneOf(r.State, "exhausted", "failed") && r.CompletedAt == nil && r.Command == nil
	return &r, nil
}

func remediationDetailsChanged(old json.RawMessage, details map[string]any) bool {
	var previous struct {
		App IOSComplianceProjection `json:"app_compliance"`
	}
	if json.Unmarshal(old, &previous) != nil {
		return true
	}
	app, ok := details["app_compliance"].(IOSComplianceProjection)
	if !ok {
		return false
	}
	a, _ := json.Marshal(previous.App.Remediation)
	b, _ := json.Marshal(app.Remediation)
	return !bytes.Equal(a, b)
}

func refreshRemediationIncident(ctx context.Context, r IOSAppRemediation) error {
	apps, err := loadComplianceApps(ctx, r.Device, r.Generation)
	if err != nil {
		return err
	}
	app := apps[r.Bundle]
	if app == nil || app.IncidentID == nil {
		return nil
	}
	var student uuid.UUID
	if err = dbForContext(ctx).QueryRow(ctx, `SELECT student_id FROM devices WHERE id=$1`, r.Device).Scan(&student); err != nil {
		return err
	}
	return observeComplianceApp(ctx, r.Device, student, r.Generation, app, time.Now().UTC(), false, true, "")
}

func remediationPushText(locale string) (string, string) {
	switch locale {
	case "tr":
		return "Otomatik kaldırma reddedildi", "Yasaklı uygulamanın otomatik kaldırılması üç kez reddedildi. Cihaz sayfasından yeniden deneyebilirsiniz."
	default:
		return "Automatic removal declined", "Automatic removal of a restricted app was declined three times. You can retry removal from the device page."
	}
}

// The policy editor already holds each affected device row. Cancel in the same
// transaction so removing and quickly re-adding a rule cannot revive a prompt.
func cancelUnblockedRemediations(ctx context.Context, tx sqlExecutor, device uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT `+remediationColumns+` FROM ios_app_remediations WHERE device_id=$1 AND completed_at IS NULL FOR UPDATE`, device)
	if err != nil {
		return err
	}
	var episodes []IOSAppRemediation
	for rows.Next() {
		r, err := scanRemediation(rows)
		if err != nil {
			rows.Close()
			return err
		}
		episodes = append(episodes, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, r := range episodes {
		always, err := remediationAlwaysBlock(ctx, device, r.Bundle)
		if err != nil {
			return err
		}
		if !always {
			if err = cancelRemediation(ctx, tx, r, "restriction_removed"); err != nil {
				return err
			}
		}
	}
	return nil
}

func remediationKnownAbsent(ctx context.Context, r IOSAppRemediation) (bool, error) {
	var absent bool
	err := dbForContext(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ios_compliance_apps a JOIN ios_app_remediations r ON r.id=$1 AND r.device_id=a.device_id AND r.generation=a.generation AND r.bundle_id=a.bundle_id WHERE a.observation='absent' AND a.observed_at>=COALESCE(r.confirmation_at,r.started_at))`, r.ID).Scan(&absent)
	return absent, err
}
