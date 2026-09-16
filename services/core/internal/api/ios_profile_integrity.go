package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"core/internal/relayconfig"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const bootstrapRegistryIdentifier = "vidi:bootstrap"
const managedProfileIncident = "ios_managed_profile_drift"
const bootstrapProfileIncident = "ios_bootstrap_profile_changed"

func ensureBootstrapExpectation(ctx context.Context, id uuid.UUID) (profileManifest, error) {
	var raw []byte
	err := dbForContext(ctx).QueryRow(ctx, `SELECT e.manifest FROM ios_bootstrap_profile_expectations e JOIN devices d ON d.id=e.device_id AND d.ios_enrollment_generation=e.enrollment_generation WHERE d.id=$1`, id).Scan(&raw)
	if err == nil {
		var m profileManifest
		err = json.Unmarshal(raw, &m)
		return m, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return profileManifest{}, err
	}
	// New enrollment manifests are frozen at download. Existing enrollment history
	// falls back only to generator-derived UUIDs, never observed data or today's signer.
	err = dbForContext(ctx).QueryRow(ctx, `SELECT ios_bootstrap_manifest FROM enrollment_tokens WHERE pre_device_id=$1 AND ios_bootstrap_manifest IS NOT NULL ORDER BY created_at DESC LIMIT 1`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		m, e := historicalBootstrapManifest(id)
		if e != nil {
			return m, e
		}
		raw, err = json.Marshal(m)
	}
	if err != nil {
		return profileManifest{}, err
	}
	_, err = dbForContext(ctx).Exec(ctx, `INSERT INTO ios_bootstrap_profile_expectations(device_id,enrollment_generation,manifest) SELECT id,ios_enrollment_generation,$2 FROM devices WHERE id=$1 AND ios_enrollment_generation IS NOT NULL ON CONFLICT DO NOTHING`, id, raw)
	var m profileManifest
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	return m, err
}

// One transaction owns acceptance, inventory projection and incident transitions.
// Duplicate terminal reports and commands from old enrollment epochs cannot restamp evidence.
func acceptProfileInventory(ctx context.Context, cmd mdmCommandRow, report commandReport) error {
	if report.Status == "Acknowledged" {
		if err := validateCommandReport("ProfileList", report); err != nil {
			return err
		}
	}
	accepted := false
	needsPostRepairRefresh := false
	err := incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		var generation uuid.UUID
		var student *uuid.UUID
		var active bool
		if err := tx.QueryRow(ctx, `SELECT ios_enrollment_generation,student_id,removed_at IS NULL AND management_ready_at IS NOT NULL FROM devices WHERE id=$1 FOR UPDATE`, cmd.DeviceID).Scan(&generation, &student, &active); err != nil {
			return err
		}
		var commandGeneration *uuid.UUID
		var processed *time.Time
		var state string
		var created time.Time
		if err := tx.QueryRow(ctx, `SELECT profile_generation,profile_processed_at,state,created_at FROM mdm_commands WHERE command_uuid=$1 FOR UPDATE`, cmd.CommandUUID).Scan(&commandGeneration, &processed, &state, &created); err != nil {
			return err
		}
		if !active || commandGeneration == nil || *commandGeneration != generation || processed != nil || oneOf(state, CommandStateAcked, CommandStateFailed) {
			return nil
		}
		if report.Status != "Acknowledged" {
			if report.Status == "NotNow" {
				return recordNotNow(ctx, cmd, report)
			}
			return failCommand(ctx, cmd, "profile_inventory_failed")
		}
		var newer bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mdm_profile_list_inventory i JOIN mdm_commands c ON c.command_uuid=i.command_uuid WHERE i.device_id=$1 AND i.generation=$2 AND c.created_at>$3)`, cmd.DeviceID, generation, created).Scan(&newer); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mdm_commands SET state='acknowledged',acknowledged_at=COALESCE(acknowledged_at,now()),completed_at=COALESCE(completed_at,now()),profile_processed_at=now() WHERE command_uuid=$1`, cmd.CommandUUID); err != nil {
			return err
		}
		if newer {
			return nil
		}
		if err := persistProfilesFromReport(ctx, cmd.DeviceID, report.ProfileList); err != nil {
			return err
		}
		var at time.Time
		if err := tx.QueryRow(ctx, `UPDATE mdm_profile_list_inventory SET generation=$2,command_uuid=$3 WHERE device_id=$1 RETURNING captured_at`, cmd.DeviceID, generation, cmd.CommandUUID).Scan(&at); err != nil {
			return err
		}
		for _, p := range report.ProfileList {
			raw, _ := json.Marshal(manifestFromProfile(p))
			if _, err := tx.Exec(ctx, `UPDATE mdm_profiles SET manifest_metadata=$3 WHERE device_id=$1 AND identifier=$2`, cmd.DeviceID, p.Identifier, raw); err != nil {
				return err
			}
		}
		expected, err := ensureBootstrapExpectation(ctx, cmd.DeviceID)
		if err != nil {
			return err
		}
		bootstrapState, dimensions := compareBootstrap(expected, report.ProfileList)
		if err = recordProfileIntegrity(ctx, cmd.DeviceID, generation, student, bootstrapRegistryIdentifier, "bootstrap", bootstrapState, at, dimensions); err != nil {
			return err
		}
		s, err := loadRelayStatus(ctx, tx, cmd.DeviceID)
		if err != nil {
			return err
		}
		// Pending command state is delivery progress, not presence evidence.
		relayState := relayIntegrityState(s, at)
		var beforeRepairAck bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ios_profile_integrity p JOIN mdm_commands c ON c.command_uuid=p.repair_command_uuid WHERE p.device_id=$1 AND p.generation=$2 AND c.acknowledged_at>=$3)`, cmd.DeviceID, generation, created).Scan(&beforeRepairAck); err != nil {
			return err
		}
		if beforeRepairAck {
			needsPostRepairRefresh = true
			relayState = profileStateUnknown
		}

		if err = recordProfileIntegrity(ctx, cmd.DeviceID, generation, student, relayconfig.Identifier, "managed", relayState, at, nil); err != nil {
			return err
		}
		accepted = true
		return nil
	})
	if err == nil && accepted {
		if needsPostRepairRefresh {
			_, _ = enqueueCommand(ctx, cmd.DeviceID, cmd.EnrollmentID, ProfileListCommandPlist(), CommandPurposeProfileList, "")
		}
		// Reconciliation is retryable by the existing Relay worker. Evidence is already durable.
		_ = reconcileDesiredProfilesAfterReport(ctx, cmd.DeviceID)
		_ = reconcileRepairJob(ctx, cmd.DeviceID)
	}
	return err
}
func relayIntegrityState(s relayStatus, at time.Time) string {
	if s.Observation.ReportedAt.IsZero() || at.Sub(s.Observation.ReportedAt) > profileListFreshness || at.Before(s.Observation.ReportedAt) {
		return profileStateUnknown
	}
	absent := oneOf(string(s.Desired.Mode), string(relayconfig.DisabledMode), string(relayconfig.FleetDisabled), string(relayconfig.Unsupported))
	if s.Desired.Mode == relayconfig.Unknown {
		return profileStateUnknown
	}
	if !s.Observation.Installed {
		if absent {
			return "intentionally_absent"
		}
		return profileStateMissing
	}
	if absent || s.Observation.PayloadUUID != s.Desired.PayloadUUID() {
		return profileStateOutdated
	}
	return profileStateCurrent
}
func profileDrifting(state string) bool { return oneOf(state, "missing", "outdated", "drifted") }
func recordProfileIntegrity(ctx context.Context, id, generation uuid.UUID, student *uuid.UUID, identifier, ownership, state string, at time.Time, dimensions map[string]string) error {
	raw, _ := json.Marshal(dimensions)
	if dimensions == nil {
		raw = []byte(`{}`)
	}
	var first *time.Time
	err := dbForContext(ctx).QueryRow(ctx, `INSERT INTO ios_profile_integrity(device_id,generation,identifier,ownership,state,observed_at,first_drift_at,last_drift_at,dimensions)
 VALUES($1,$2,$3,$4,$5,$6::timestamptz,CASE WHEN $7 THEN $6::timestamptz END,CASE WHEN $7 THEN $6::timestamptz END,$8)
 ON CONFLICT(device_id,generation,identifier) DO UPDATE SET state=EXCLUDED.state,observed_at=EXCLUDED.observed_at,dimensions=EXCLUDED.dimensions,
 first_drift_at=CASE WHEN $7 THEN COALESCE(ios_profile_integrity.first_drift_at,$6::timestamptz) WHEN $5='unknown' THEN ios_profile_integrity.first_drift_at END,
 last_drift_at=CASE WHEN $7 THEN $6::timestamptz ELSE ios_profile_integrity.last_drift_at END,
 repair_command_uuid=CASE WHEN $5 IN ('current','intentionally_absent') OR ($7 AND ios_profile_integrity.first_drift_at IS NULL) THEN NULL ELSE ios_profile_integrity.repair_command_uuid END
 RETURNING first_drift_at`, id, generation, identifier, ownership, state, at, profileDrifting(state), raw).Scan(&first)
	if err != nil {
		return err
	}
	if state == profileStateUnknown {
		return nil
	}
	kind := managedProfileIncident
	if ownership == "bootstrap" {
		kind = bootstrapProfileIncident
	}
	_, err = ObserveIncident(ctx, IncidentObservation{Type: kind, Key: id.String() + ":" + generation.String() + ":" + identifier, DeviceID: &id, StudentID: student, At: at, EvidenceAt: &at, Since: first, Healthy: !profileDrifting(state), Confirmed: ownership == "bootstrap" && profileDrifting(state), Details: map[string]any{"profile_identifier": identifier, "status": state}})
	return err
}
func loadIntegritySummary(ctx context.Context, id uuid.UUID, identifier, ownership, name string) (profileSummary, error) {
	s := profileSummary{Identifier: identifier, Ownership: ownership, DisplayName: name, State: profileStateUnknown, Desired: "required"}
	managedObservationState := ""
	if ownership == "managed" {
		relay, err := loadRelayStatus(ctx, dbForContext(ctx), id)
		if err != nil {
			return s, err
		}
		managedObservationState = relayIntegrityState(relay, time.Now())
		s.DesiredHash = relay.Revision
		s.Desired = "unknown"
		switch relay.Desired.Mode {
		case relayconfig.Strict, relayconfig.Weaker:
			s.Desired = "enabled"
		case relayconfig.DisabledMode, relayconfig.FleetDisabled, relayconfig.Unsupported:
			s.Desired = "disabled"
		}
	}
	var raw []byte
	var state string
	var at *time.Time
	var commandState *string
	var commandAt, commandCreated *time.Time
	err := dbForContext(ctx).QueryRow(ctx, `SELECT p.state,p.observed_at,p.dimensions,c.state,c.acknowledged_at,c.created_at FROM ios_profile_integrity p JOIN devices d ON d.id=p.device_id AND d.ios_enrollment_generation=p.generation LEFT JOIN mdm_commands c ON c.command_uuid=p.repair_command_uuid WHERE p.device_id=$1 AND p.identifier=$2 AND d.removed_at IS NULL`, id, identifier).Scan(&state, &at, &raw, &commandState, &commandAt, &commandCreated)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.LastProfileListAt = at
	if profileListIsFresh(at) {
		if ownership == "managed" && managedObservationState != "unknown" && managedObservationState != state {
			return s, nil
		}
		s.State = state
		if profileDrifting(state) && ownership == "managed" && commandState != nil {
			if oneOf(*commandState, CommandStateQueued, CommandStatePending, CommandStateNotNow, CommandStateAcked) {
				s.State = "pending_repair"
			}
			if *commandState == CommandStateFailed || (*commandState == CommandStateAcked && commandAt != nil && at.After(*commandAt)) {
				s.State = "repair_failed"
			}
		}
		s.RepairNeeded = ownership == "managed" && s.Desired == "enabled" && oneOf(state, "missing", "outdated") && s.State != "pending_repair"
		if commandCreated != nil && !commandCreated.Before(*at) {
			s.RepairNeeded = false
		}
		_ = json.Unmarshal(raw, &s.Dimensions)
	}
	return s, nil
}
func profileRepairRuntime(ctx context.Context, exec sqlExecutor, id uuid.UUID) (bool, error) {
	var global, override string
	err := exec.QueryRow(ctx, `SELECT COALESCE((SELECT value #>> '{}' FROM system_settings WHERE key='ios_profile_repair'),'disabled'),COALESCE((SELECT runtime_override FROM ios_profile_repair_devices WHERE device_id=$1),'inherit')`, id).Scan(&global, &override)
	return (override == "enabled" || override == "inherit" && global == "enabled") && err == nil, err
}
func profileRepairAllowed(ctx context.Context, exec sqlExecutor, id uuid.UUID) (bool, error) {
	enabled, err := profileRepairRuntime(ctx, exec, id)
	if err != nil || !enabled {
		return false, err
	}
	var allowed bool
	err = exec.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ios_profile_integrity p JOIN devices d ON d.id=p.device_id AND d.ios_enrollment_generation=p.generation JOIN users u ON u.id=d.student_id WHERE p.device_id=$1 AND p.identifier=$2 AND p.state IN ('missing','outdated') AND p.observed_at>=now()-interval '45 minutes' AND p.observed_at<=now() AND d.removed_at IS NULL AND d.management_ready_at IS NOT NULL AND u.is_active AND (p.repair_command_uuid IS NULL OR EXISTS(SELECT 1 FROM mdm_commands c WHERE c.command_uuid=p.repair_command_uuid AND c.state IN ('acknowledged','failed') AND c.created_at<p.observed_at)))`, id, relayconfig.Identifier).Scan(&allowed)
	return allowed, err
}

type profileRepairTeacherKey struct{}

func requireProfileRepair(ctx context.Context, id uuid.UUID) error {
	allowed, err := profileRepairAllowed(ctx, dbForContext(ctx), id)
	if err != nil {
		return err
	}
	if !allowed {
		enabled, e := profileRepairRuntime(ctx, dbForContext(ctx), id)
		if e == nil && enabled {
			summary, e := loadIntegritySummary(ctx, id, relayconfig.Identifier, "managed", "Vidi Network Relay")
			if e == nil && summary.State == "pending_repair" {
				return nil
			}
		}
		return fmt.Errorf("profile repair unavailable")
	}
	for _, desired := range desiredProfiles() {
		if desired.Identifier == relayconfig.Identifier && desired.Ownership == "managed" && desired.Reconcile != nil {
			return desired.Reconcile(ctx, id)
		}
	}
	return fmt.Errorf("trusted repair entry unavailable")
}
