package relayconfig

import (
	"encoding/base64"
	"errors"
	"time"

	"github.com/google/uuid"
	"howett.net/plist"
)

// BuildCandidate renders a profile in memory for contract verification only.
// Production registry delivery is blocked; this function must never back a
// profile-download API. Callers must not log or persist its returned bytes.
func BuildCandidate(d Desired, credential string) ([]byte, error) {
	if d.Mode != Strict && d.Mode != Weaker {
		return nil, errors.New("relay profile is not desired")
	}
	if d.DeviceID == uuid.Nil || d.CredentialGeneration == uuid.Nil || d.KeyID == "" || d.Endpoint != Endpoint {
		return nil, errors.New("relay candidate configuration is incomplete")
	}
	// Desired fields are exported for future serialization. Revalidate them so
	// callers cannot construct an unsafe profile by skipping Resolve.
	extras := make([]string, 0, len(d.Exclusions))
	for _, domain := range d.Exclusions {
		if domain != "umitylmz.com" && domain != "push.apple.com" && domain != "captive.apple.com" {
			extras = append(extras, domain)
		}
	}
	canonical, err := Resolve(Device{ID: d.DeviceID, OSVersion: d.OSVersion, HasDeviceInformation: true,
		Override: d.Override, CredentialGeneration: d.CredentialGeneration, KeyID: d.KeyID}, Config{AdditionalExcludedDomains: extras})
	if err != nil || canonical.Revision() != d.Revision() {
		return nil, errors.New("relay candidate configuration is not canonical")
	}
	// Restrict the header to a 256-bit unpadded base64url credential. Neither
	// caller-controlled header names nor authentication URL parameters exist.
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(credential)
	if err != nil || len(credential) != 43 || len(decoded) != 32 {
		return nil, errors.New("invalid relay credential")
	}
	payload := map[string]any{
		"PayloadType": PayloadType, "PayloadVersion": 1,
		"PayloadIdentifier":  Identifier + ".settings",
		"PayloadUUID":        uuid.NewSHA1(d.DeviceID, []byte("relay-settings:"+d.Revision())).String(),
		"PayloadDisplayName": "Vidi Network Relay",
		"ExcludedDomains":    d.Exclusions,
		"Relays": []any{map[string]any{
			"HTTP3RelayURL": d.Endpoint, "HTTP2RelayURL": d.Endpoint,
			"AdditionalHTTPHeaderFields": map[string]string{
				"Proxy-Authorization": "Bearer " + d.DeviceID.String() + "." + credential,
			},
		}},
	}
	if d.Mode == Strict {
		payload["UIToggleEnabled"] = false
		payload["AllowDNSFailover"] = false
	}
	// Deliberately absent: MatchDomains, MatchFQDNs, PayloadCertificateUUID,
	// certificate payloads and the bootstrap MDM/identity/DNS payloads.
	return plist.Marshal(map[string]any{
		"PayloadType": "Configuration", "PayloadVersion": 1,
		"PayloadIdentifier": Identifier, "PayloadUUID": d.PayloadUUID(),
		"PayloadDisplayName": "Vidi Network Relay", "PayloadScope": "System",
		"PayloadContent": []any{payload},
	}, plist.XMLFormat)
}

type Action string

const (
	Wait    Action = "wait"
	Install Action = "install"
	Remove  Action = "remove"
	Current Action = "current"
	Blocked Action = "rollout_blocked"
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

// PlanCandidate is pure planning for the future DesiredProfile adapter. It does
// not enqueue commands or claim that the current database registry implements it.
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
	if d.Mode == DisabledMode || d.Mode == Unsupported {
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
func DeliveryAction(d Desired, observed Observation, now time.Time) Action {
	action := PlanCandidate(d, observed, now)
	if action == Install && !DeliveryReady {
		return Blocked
	}
	return action
}
