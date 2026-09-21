package api

import (
	"context"
	"fmt"
	"time"

	"core/internal/relayconfig"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── Vidi desired-profile registry ─────────────────────────────────────────────
//
// The registry is deliberately small and Vidi-owned: every entry has a stable
// top-level PayloadIdentifier, a deterministic version, a trusted builder,
// and an expected presence policy. Future profiles (web filter, managed Wi-Fi)
// plug in here without exposing a generic arbitrary-profile system.

// DesiredProfile describes one Vidi-managed profile.
type DesiredProfile struct {
	// Identifier is the stable registry key. Managed entries use their top-level
	// PayloadIdentifier; bootstrap resolves its per-device identity from the manifest.
	Identifier string
	Ownership  string
	// Revision is Vidi's application-level desired definition revision. It is
	// separate from Apple's PayloadVersion in the installed profile.
	Revision int64
	// Purpose is a short machine label used for command dedup.
	Purpose string
	// Build renders the profile for the given device, embedding
	// device-scoped data.
	Build func(profileURL string) ([]byte, error)
	// DisplayName is used when reporting the stored profile row.
	DisplayName string
	// Resolve and Reconcile support deterministic per-device configuration hashes.
	Resolve   func(context.Context, uuid.UUID) (profileSummary, error)
	Reconcile func(context.Context, uuid.UUID) error
}

// desiredProfiles is the trusted registry. Relay installation always uses the
// encrypted dedicated-identity path; there is no arbitrary-profile upload API.
func desiredProfiles() []DesiredProfile {
	return []DesiredProfile{{Identifier: bootstrapRegistryIdentifier, Ownership: "bootstrap", DisplayName: "Enrollment + DNS", Resolve: func(ctx context.Context, id uuid.UUID) (profileSummary, error) {
		return loadIntegritySummary(ctx, id, bootstrapRegistryIdentifier, "bootstrap", "Enrollment + DNS")
	}}, {Ownership: "managed", Identifier: relayconfig.Identifier, Purpose: relayPurpose, DisplayName: "Vidi Network Relay", Reconcile: reconcileRelayDevice,
		Build: func(string) ([]byte, error) { return nil, errRelayDeliveryBlocked },
		Resolve: func(ctx context.Context, id uuid.UUID) (profileSummary, error) {
			return loadIntegritySummary(ctx, id, relayconfig.Identifier, "managed", "Vidi Network Relay")
		}}}
}

func desiredRevisionForIdentifier(identifier string) int64 {
	for _, desired := range desiredProfiles() {
		if desired.Identifier == identifier {
			return desired.Revision
		}
	}
	return 0
}

// reconcileDesiredProfilesAfterReport re-evaluates the desired registry
// against the freshly persisted mdm_profiles state and enqueues installs for
// missing or outdated Vidi-managed profiles. It is called after every
// acknowledged ProfileList and never claims health beyond presence.
func reconcileDesiredProfilesAfterReport(ctx context.Context, deviceID uuid.UUID) error {
	_, err := enrollmentIDForDevice(ctx, deviceID)
	if err != nil {
		return err
	}
	for _, desired := range desiredProfiles() {
		if desired.Reconcile != nil {
			if err := desired.Reconcile(ctx, deviceID); err != nil {
				return err
			}
		}
	}
	return nil
}

// profile presence states.
const (
	profileStateCurrent  = "current"
	profileStateMissing  = "missing"
	profileStateOutdated = "outdated"
	profileStateUnknown  = "unknown"
)

const profileListFreshness = 45 * time.Minute

func profileStateFor(ctx context.Context, deviceID uuid.UUID, identifier string) (string, error) {
	var at *time.Time
	if err := dbForContext(ctx).QueryRow(ctx, `SELECT p.captured_at FROM mdm_profile_list_inventory p JOIN devices d ON d.id=p.device_id AND d.ios_enrollment_generation=p.generation WHERE d.id=$1 AND d.removed_at IS NULL`, deviceID).Scan(&at); err != nil {
		if err == pgx.ErrNoRows {
			return profileStateUnknown, nil
		}
		return "", err
	}
	if !profileListIsFresh(at) {
		return profileStateUnknown, nil
	}
	var installed bool
	err := dbForContext(ctx).QueryRow(ctx, `SELECT installed FROM mdm_profiles WHERE device_id = $1 AND identifier = $2`, deviceID, identifier).Scan(&installed)
	if err == pgx.ErrNoRows {
		return profileStateMissing, nil
	}
	if err != nil {
		return "", err
	}
	if !installed {
		return profileStateMissing, nil
	}
	return profileStateCurrent, nil
}

// enqueueProfileInstall sends a trusted-built profile to the device through
// the NanoMDM command layer. The payload itself is already the full
// InstallProfile command plist produced by a Vidi builder.
func enqueueProfileInstall(ctx context.Context, deviceID uuid.UUID, enrollmentID string, desired DesiredProfile, command []byte) error {
	_, err := enqueueCommand(ctx, deviceID, enrollmentID, command, desired.Purpose, desired.Identifier)
	return err
}

// InstallProfileCommandPlistOrBuild renders the command for a desired profile
// using its trusted builder.
func InstallProfileCommandPlistOrBuild(desired DesiredProfile) ([]byte, error) {
	if desired.Ownership == "bootstrap" || desired.Build == nil {
		return nil, fmt.Errorf("profile is observation-only")
	}
	payload, err := desired.Build("")
	if err != nil {
		return nil, fmt.Errorf("build profile %s: %w", desired.Identifier, err)
	}
	return InstallProfileCommandPlist(payload), nil
}

// enrollmentIDForDevice resolves the NanoMDM enrollment id. On iOS the
// devices.udid column stores the enrollment id exactly as NanoMDM issued it.
func enrollmentIDForDevice(ctx context.Context, deviceID uuid.UUID) (string, error) {
	var enrollmentID string
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT udid FROM devices WHERE id = $1`, deviceID,
	).Scan(&enrollmentID); err != nil {
		return "", fmt.Errorf("resolve enrollment id: %w", err)
	}
	return enrollmentID, nil
}

// profileSummary is the teacher-facing reconciliation state for one Vidi
// managed profile.
type profileSummary struct {
	Desired                   string            `json:"desired"`
	Ownership                 string            `json:"ownership"`
	RepairNeeded              bool              `json:"repair_needed"`
	Dimensions                map[string]string `json:"dimensions,omitempty"`
	Identifier                string            `json:"identifier"`
	DesiredHash               string            `json:"desired_hash,omitempty"`
	DisplayName               string            `json:"display_name"`
	State                     string            `json:"state"`
	DesiredRevision           int64             `json:"desired_revision"`
	ObservedPayloadIdentifier *string           `json:"observed_payload_identifier,omitempty"`
	ObservedPayloadUUID       *string           `json:"observed_payload_uuid,omitempty"`
	ObservedPayloadVersion    *int64            `json:"observed_payload_version,omitempty"`
	InstalledAt               *time.Time        `json:"installed_at"`
	LastProfileListAt         *time.Time        `json:"last_profile_list_at"`
}

// collectProfileSummaries returns the desired-profile reconciliation state for
// a device: current/missing/outdated, or unknown when no ProfileList report
// has completed yet.
func collectProfileSummaries(ctx context.Context, deviceID uuid.UUID) ([]profileSummary, error) {
	summaries := make([]profileSummary, 0, len(desiredProfiles()))
	for _, desired := range desiredProfiles() {
		if desired.Resolve != nil {
			summary, err := desired.Resolve(ctx, deviceID)
			if err != nil {
				return nil, err
			}
			summaries = append(summaries, summary)
			continue
		}
		summary := profileSummary{
			Identifier:      desired.Identifier,
			DisplayName:     desired.DisplayName,
			DesiredRevision: desired.Revision,
		}
		var installed bool
		var desiredRevision int64
		var observedIdentifier, observedUUID *string
		var observedVersion *int64
		var installedAt *time.Time
		var lastProfileListAt *time.Time
		err := dbForContext(ctx).QueryRow(ctx,
			`SELECT installed, desired_revision, observed_payload_identifier, observed_payload_uuid, observed_payload_version, installed_at, last_profile_list_at
			 FROM mdm_profiles WHERE device_id = $1 AND identifier = $2`,
			deviceID, desired.Identifier,
		).Scan(&installed, &desiredRevision, &observedIdentifier, &observedUUID, &observedVersion, &installedAt, &lastProfileListAt)
		if err == pgx.ErrNoRows {
			summary.State = profileStateUnknown
		} else if err != nil {
			return nil, err
		} else if !profileListIsFresh(lastProfileListAt) {
			summary.State = profileStateUnknown
		} else if !installed {
			summary.State = profileStateMissing
		} else if desiredRevision < desired.Revision {
			summary.State = profileStateOutdated
		} else if observedIdentifier == nil || *observedIdentifier != desired.Identifier || observedUUID == nil || *observedUUID == "" {
			summary.State = profileStateUnknown
		} else if !profileListIsFresh(lastProfileListAt) {
			summary.State = profileStateUnknown
		} else {
			summary.State = profileStateCurrent
			summary.InstalledAt = installedAt
		}
		summary.DesiredRevision = desiredRevision
		summary.ObservedPayloadIdentifier = observedIdentifier
		summary.ObservedPayloadUUID = observedUUID
		summary.ObservedPayloadVersion = observedVersion
		summary.LastProfileListAt = lastProfileListAt
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

func profileListIsFresh(at *time.Time) bool {
	if at == nil {
		return false
	}
	age := time.Since(at.UTC())
	return age >= 0 && age <= profileListFreshness
}

func desiredRepairState(ctx context.Context, device uuid.UUID, desired DesiredProfile) (string, error) {
	if desired.Resolve != nil {
		summary, err := desired.Resolve(ctx, device)
		return summary.State, err
	}
	return profileStateFor(ctx, device, desired.Identifier)
}
