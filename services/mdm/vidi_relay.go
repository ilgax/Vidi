package pgsql

import (
	"bytes"
	"errors"
	"os"

	"github.com/micromdm/nanomdm/mdm"
	"github.com/micromdm/nanomdm/storage/pgsql/relaysecure"
	"github.com/micromdm/plist"
)

var errVidiRelay = errors.New("relay encrypted command unavailable")

func vidiRelayEnvelope(raw []byte) (string, error) {
	var v struct {
		Command struct{ VidiRelaySealedCommand string }
	}
	if plist.Unmarshal(raw, &v) != nil || v.Command.VidiRelaySealedCommand == "" {
		return "", errVidiRelay
	}
	return v.Command.VidiRelaySealedCommand, nil
}

// Called before storage. A private-key profile is never accepted in plaintext.
// Only a single enrollment can receive each authenticated encrypted envelope.
func vidiRelayValidate(ids []string, cmd *mdm.Command) error {
	if relaysecure.IsCommand(cmd.Raw) {
		if len(ids) != 1 {
			return errVidiRelay
		}
		_, err := vidiRelayOpen(cmd, ids[0])
		return err
	}
	if cmd.Command.RequestType != "InstallProfile" {
		return nil
	}
	var v struct{ Command struct{ Payload []byte } }
	if plist.Unmarshal(cmd.Raw, &v) != nil {
		return errVidiRelay
	}
	// Existing ordinary profiles remain untouched. Relay must use our envelope.
	if bytes.Contains(v.Command.Payload, []byte("com.vidi.ios.relay")) || bytes.Contains(v.Command.Payload, []byte("com.apple.relay.managed")) {
		return errVidiRelay
	}
	return nil
}
func vidiRelayOpen(cmd *mdm.Command, enrollment string) (*mdm.Command, error) {
	if !relaysecure.IsCommand(cmd.Raw) {
		return cmd, nil
	}
	keyring, err := relaysecure.Load(os.Getenv("RELAY_STORAGE_KEYRING_FILE"))
	if err != nil {
		return nil, errVidiRelay
	}
	encoded, err := vidiRelayEnvelope(cmd.Raw)
	if err != nil {
		return nil, errVidiRelay
	}
	raw, err := relaysecure.OpenCommand(keyring, encoded, cmd.CommandUUID, enrollment)
	if err != nil {
		return nil, errVidiRelay
	}
	decoded, err := mdm.DecodeCommand(raw)
	if err != nil || decoded.CommandUUID != cmd.CommandUUID || decoded.Command.RequestType != "InstallProfile" {
		return nil, errVidiRelay
	}
	var envelope struct{ Command struct{ Payload []byte } }
	var profile struct{ PayloadIdentifier string }
	if plist.Unmarshal(raw, &envelope) != nil || plist.Unmarshal(envelope.Command.Payload, &profile) != nil || profile.PayloadIdentifier != "com.vidi.ios.relay" {
		return nil, errVidiRelay
	}
	decoded.Sensitive = true
	return decoded, nil
}
