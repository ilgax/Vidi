package relayconfig

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"howett.net/plist"
)

// BuildCandidate renders a profile in memory for contract verification only.
// This identity-free contract artifact must never back a
// profile-download API. Callers must not log or persist its returned bytes.
func BuildCandidate(d Desired) ([]byte, error) { return build(d, nil, "", uuid.Nil) }

// BuildProfile is called only by the trusted sensitive-command delivery path.
func BuildProfile(d Desired, archive []byte, password string, identity uuid.UUID) ([]byte, error) {
	if len(archive) == 0 || password == "" || identity == uuid.Nil || len(d.IdentityRevision) != 64 {
		return nil, errors.New("relay identity missing")
	}
	return build(d, archive, password, identity)
}
func build(d Desired, archive []byte, password string, identity uuid.UUID) ([]byte, error) {
	if d.Mode != Strict && d.Mode != Weaker {
		return nil, errors.New("relay profile is not desired")
	}
	if d.DeviceID == uuid.Nil || d.Endpoint != Endpoint {
		return nil, errors.New("relay candidate configuration is incomplete")
	}
	// Desired fields are exported for future serialization. Revalidate them so
	// callers cannot construct an unsafe profile by skipping Resolve.
	extras := make([]string, 0, len(d.Exclusions))
	for _, domain := range d.Exclusions {
		if !IsMandatoryExclusion(domain) {
			extras = append(extras, domain)
		}
	}
	canonical, err := Resolve(Device{ID: d.DeviceID, OSVersion: d.OSVersion, HasDeviceInformation: true,
		Override: d.Override, IdentityRevision: d.IdentityRevision}, Config{AdditionalExcludedDomains: extras, FleetEnabled: &d.FleetEnabled, RelayEndpoint: d.Endpoint})
	if err != nil || canonical.Revision() != d.Revision() {
		return nil, errors.New("relay candidate configuration is not canonical")
	}
	payload := map[string]any{
		"PayloadType": PayloadType, "PayloadVersion": 1,
		"PayloadIdentifier":  Identifier + ".settings",
		"PayloadUUID":        uuid.NewSHA1(d.DeviceID, []byte("relay-settings:"+d.Revision())).String(),
		"PayloadDisplayName": "Vidi Network Relay",
		"ExcludedDomains":    d.Exclusions,
		"Relays": []any{map[string]any{
			"HTTP3RelayURL": d.Endpoint,
		}},
	}
	if d.Mode == Strict {
		payload["UIToggleEnabled"] = false
		payload["AllowDNSFailover"] = false
	}
	content := []any{payload}
	if identity != uuid.Nil {
		payload["Relays"].([]any)[0].(map[string]any)["PayloadCertificateUUID"] = identity.String()
		content = append([]any{map[string]any{
			"PayloadType": "com.apple.security.pkcs12", "PayloadVersion": 1,
			"PayloadIdentifier": Identifier + ".identity", "PayloadUUID": identity.String(),
			"PayloadDisplayName": "Vidi Relay Identity", "PayloadContent": archive,
			"Password": password,
		}}, content...)
	}
	// No positive match restrictions and no bootstrap/MDM/DNS payloads.
	return plist.Marshal(map[string]any{
		"PayloadType": "Configuration", "PayloadVersion": 1,
		"PayloadIdentifier": Identifier, "PayloadUUID": d.PayloadUUID(),
		"PayloadDisplayName": "Vidi Network Relay", "PayloadScope": "System",
		"PayloadContent": content,
	}, plist.XMLFormat)
}

type Action string

const (
	Wait    Action = "wait"
	Install Action = "install"
	Remove  Action = "remove"
	Current Action = "current"
	// Blocked means an install is wanted but real Relay infrastructure is not
	// usable. It is not a rollout gate and never rewrites desired state.
	Blocked Action = "infrastructure_unavailable"
)

// Observation is only ProfileList evidence, never evidence of packet forwarding.
type Observation struct {
	ReportedAt        time.Time
	Installed         bool
	PayloadIdentifier string
	PayloadUUID       string
	// Pending covers install AND remove under the same per-device/profile lock.
	Pending bool
}

// PlanCandidate computes presence actions independently of authentication readiness.
func PlanCandidate(d Desired, observed Observation, now time.Time) Action {
	if observed.Pending {
		return Wait
	}
	if observed.ReportedAt.IsZero() || observed.ReportedAt.After(now) || now.Sub(observed.ReportedAt) > 15*time.Minute {
		return Wait
	}
	if d.Mode == Unknown {
		return Wait
	}
	if d.Mode == DisabledMode || d.Mode == FleetDisabled || d.Mode == Unsupported {
		if observed.Installed && observed.PayloadIdentifier == Identifier {
			return Remove
		}
		return Current
	}
	if !observed.Installed || observed.PayloadIdentifier != Identifier || observed.PayloadUUID != d.PayloadUUID() {
		return Install
	}
	return Current
}

// DeliveryAction prevents a candidate install from crossing the rollout gate.
// Removal is allowed independently so recovery never requires a working relay.
func DeliveryAction(d Desired, observed Observation, now time.Time, ready bool) Action {
	action := PlanCandidate(d, observed, now)
	if action == Install && !ready {
		return Blocked
	}
	return action
}
