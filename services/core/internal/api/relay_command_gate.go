package api

import (
	"errors"

	"core/internal/relayconfig"

	"howett.net/plist"
)

var errRelayDeliveryBlocked = errors.New("relay delivery blocked: transport and sensitive command storage are not ready")
var errOpaqueProfileCommand = errors.New("profile command cannot be safely inspected")

// checkRelayCommandGate runs before BOTH Vidi persistence and NanoMDM delivery.
// NanoMDM also persists raw commands: redacting mdm_commands alone is insufficient.
// Relay installation cannot be enabled by an environment variable or API caller.
// Removal deliberately remains available through the existing trusted builders.
func checkRelayCommandGate(command []byte, identifier string) error {
	var envelope struct {
		Command struct {
			RequestType string
			Payload     []byte
		}
	}
	if _, err := plist.Unmarshal(command, &envelope); err != nil {
		// Never propagate parser errors: they can include secret-bearing input.
		return errOpaqueProfileCommand
	}
	if envelope.Command.RequestType != "InstallProfile" {
		return nil
	}
	if identifier == relayconfig.Identifier {
		return errRelayDeliveryBlocked
	}
	var profile map[string]any
	if _, err := plist.Unmarshal(envelope.Command.Payload, &profile); err != nil || profile == nil {
		// Signed/opaque payloads need a reviewed inspection path before delivery.
		// No current production managed profile builder uses them. Bootstrap
		// signing/download does not use this command path.
		return errOpaqueProfileCommand
	}
	return inspectRelayPayload(profile, 0)
}

func inspectRelayPayload(payload map[string]any, depth int) error {
	if depth > 8 {
		return errOpaqueProfileCommand
	}
	if payload["PayloadType"] == relayconfig.PayloadType || payload["PayloadIdentifier"] == relayconfig.Identifier {
		return errRelayDeliveryBlocked
	}
	if children, ok := payload["PayloadContent"].([]any); ok {
		for _, child := range children {
			dict, ok := child.(map[string]any)
			if !ok {
				return errOpaqueProfileCommand
			}
			if err := inspectRelayPayload(dict, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
