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
	// Version is bumped whenever the built payload changes so ProfileList
	// comparisons can detect outdated installs.
	Version int64
	// Purpose is a short machine label used for command dedup.
	Purpose string
	// Build renders the profile for the given device (Vidi device id plus
	// its NanoMDM enrollment id), embedding device-scoped data.
	Build func(repairURL string) ([]byte, error)
	// DisplayName is used when reporting the stored profile row.
	DisplayName string
}

// desiredProfiles is the ordered registry. The first managed profile is the
// Vidi Repair Web Clip; its payload identifier also carries the per-device
// suffix so ProfileList can recognize an install for the same device.
func desiredProfiles() []DesiredProfile {
	return []DesiredProfile{
		{
			Identifier:  "com.vidi.repair.webclip",
			Version:     webClipProfileVersion,
			Purpose:     CommandPurposeWebClipInstall,
			DisplayName: "Vidi",
			Build:       buildRepairWebClipProfile,
		},
	}
}

// webClipProfileVersion is embedded in the Web Clip payload; bump it when the
// profile definition or icon changes so reconciliation detects outdated
// installs.
const webClipProfileVersion = 1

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

func profileStateFor(ctx context.Context, deviceID uuid.UUID, identifier string) (string, error) {
	var installed bool
	var version int64
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT installed, version FROM mdm_profiles WHERE device_id = $1 AND identifier = $2`,
		deviceID, identifier,
	).Scan(&installed, &version)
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
			if version < desired.Version {
				return profileStateOutdated, nil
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
	Identifier  string     `json:"identifier"`
	DisplayName string     `json:"display_name"`
	State       string     `json:"state"`
	Version     int64      `json:"version"`
	InstalledAt *time.Time `json:"installed_at"`
}

// collectProfileSummaries returns the desired-profile reconciliation state for
// a device: current/missing/outdated, or unknown when no ProfileList report
// has completed yet.
func collectProfileSummaries(ctx context.Context, deviceID uuid.UUID) ([]profileSummary, error) {
	summaries := make([]profileSummary, 0, len(desiredProfiles()))
	for _, desired := range desiredProfiles() {
		summary := profileSummary{
			Identifier:  desired.Identifier,
			DisplayName: desired.DisplayName,
			Version:     desired.Version,
		}
		var installed bool
		var version int64
		var installedAt *time.Time
		err := dbForContext(ctx).QueryRow(ctx,
			`SELECT installed, version, installed_at FROM mdm_profiles WHERE device_id = $1 AND identifier = $2`,
			deviceID, desired.Identifier,
		).Scan(&installed, &version, &installedAt)
		if err == pgx.ErrNoRows {
			summary.State = profileStateUnknown
		} else if err != nil {
			return nil, err
		} else if !installed {
			summary.State = profileStateMissing
		} else if version < desired.Version {
			summary.State = profileStateOutdated
		} else {
			summary.State = profileStateCurrent
			summary.InstalledAt = installedAt
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}
