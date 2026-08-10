package api

import (
	"context"
	"fmt"
	"strings"
	"time"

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
	// Identifier is the stable top-level PayloadIdentifier.
	Identifier string
	// Revision is Vidi's application-level desired definition revision. It is
	// separate from Apple's PayloadVersion in the installed profile.
	Revision int64
	// Purpose is a short machine label used for command dedup.
	Purpose string
	// Build renders the profile for the given device (Vidi device id plus
	// its NanoMDM enrollment id), embedding device-scoped data.
	Build func(repairURL string) ([]byte, error)
	// DisplayName is used when reporting the stored profile row.
	DisplayName string
}

// desiredProfiles is the ordered registry. The first managed profile is the
// Vidi Repair Web Clip, identified by its stable top-level PayloadIdentifier.
func desiredProfiles() []DesiredProfile {
	return []DesiredProfile{
		{
			Identifier:  "com.vidi.repair.webclip",
			Revision:    webClipDesiredRevision,
			Purpose:     CommandPurposeWebClipInstall,
			DisplayName: "Vidi",
			Build:       buildRepairWebClipProfile,
		},
	}
}

// Apple PayloadVersion remains fixed at Apple's documented value. Vidi uses a
// separate desired revision for application-level reconciliation.
const (
	applePayloadVersion    = 1
	webClipDesiredRevision = 1
)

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
	enrollmentID, err := enrollmentIDForDevice(ctx, deviceID)
	if err != nil {
		return err
	}
	for _, desired := range desiredProfiles() {
		state, err := profileStateFor(ctx, deviceID, desired.Identifier)
		if err != nil {
			return err
		}
		switch state {
		case profileStateMissing, profileStateOutdated:
			repairURL, err := repairURLForDevice(ctx, deviceID)
			if err != nil {
				return err
			}
			plist, err := InstallProfileCommandPlistOrBuild(desired, repairURL)
			if err != nil {
				return err
			}
			if err := enqueueProfileInstall(ctx, deviceID, enrollmentID, desired, plist); err != nil {
				if err == errCommandDuplicatePending {
					continue
				}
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

const profileListFreshness = 15 * time.Minute

func profileStateFor(ctx context.Context, deviceID uuid.UUID, identifier string) (string, error) {
	var installed bool
	var desiredRevision int64
	var observedIdentifier, observedUUID *string
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT installed, desired_revision, observed_payload_identifier, observed_payload_uuid
		 FROM mdm_profiles WHERE device_id = $1 AND identifier = $2`,
		deviceID, identifier,
	).Scan(&installed, &desiredRevision, &observedIdentifier, &observedUUID)
	if err == pgx.ErrNoRows {
		return profileStateMissing, nil
	}
	if err != nil {
		return "", fmt.Errorf("read profile state: %w", err)
	}
	if !installed {
		return profileStateMissing, nil
	}
	for _, desired := range desiredProfiles() {
		if desired.Identifier == identifier {
			if desiredRevision < desired.Revision {
				return profileStateOutdated, nil
			}
			if observedIdentifier == nil || *observedIdentifier != identifier || observedUUID == nil || *observedUUID == "" {
				return profileStateUnknown, nil
			}
			return profileStateCurrent, nil
		}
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
// using its trusted builder, keeping the repair-URL expansion in one place.
func InstallProfileCommandPlistOrBuild(desired DesiredProfile, repairURL string) ([]byte, error) {
	payload, err := desired.Build(repairURL)
	if err != nil {
		return nil, fmt.Errorf("build profile %s: %w", desired.Identifier, err)
	}
	return InstallProfileCommandPlist(payload), nil
}

// repairURLForDevice builds the public Fix Issue URL carrying the device's
// repair capability token. The token is the only credential in the URL; it
// cannot read teacher data or issue arbitrary MDM commands.
func repairURLForDevice(ctx context.Context, deviceID uuid.UUID) (string, error) {
	token, err := getOrCreateRepairToken(ctx, deviceID)
	if err != nil {
		return "", err
	}
	base := strings.TrimRight(fixIssuePublicBase, "/")
	return fmt.Sprintf("%s/fix-issue/%s", base, token), nil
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
	Identifier                string     `json:"identifier"`
	DisplayName               string     `json:"display_name"`
	State                     string     `json:"state"`
	DesiredRevision           int64      `json:"desired_revision"`
	ObservedPayloadIdentifier *string    `json:"observed_payload_identifier,omitempty"`
	ObservedPayloadUUID       *string    `json:"observed_payload_uuid,omitempty"`
	ObservedPayloadVersion    *int64     `json:"observed_payload_version,omitempty"`
	InstalledAt               *time.Time `json:"installed_at"`
	LastProfileListAt         *time.Time `json:"-"`
}

// collectProfileSummaries returns the desired-profile reconciliation state for
// a device: current/missing/outdated, or unknown when no ProfileList report
// has completed yet.
func collectProfileSummaries(ctx context.Context, deviceID uuid.UUID) ([]profileSummary, error) {
	summaries := make([]profileSummary, 0, len(desiredProfiles()))
	for _, desired := range desiredProfiles() {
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
