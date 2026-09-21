package api

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"core/internal/relayconfig"

	"github.com/google/uuid"
	"howett.net/plist"
)

func TestRelayBlockedBeforePersistenceAndNanoMDM(t *testing.T) {
	device := relayconfig.Device{ID: uuid.New(), OSVersion: "26.0", HasDeviceInformation: true}
	desired, err := relayconfig.Resolve(device, relayconfig.Config{})
	if err != nil {
		t.Fatal(err)
	}
	secret := "never-persist-this-relay-secret"
	profile, err := relayconfig.BuildCandidate(desired)
	if err != nil {
		t.Fatal(err)
	}
	// A crafted secret-bearing command must be rejected even though the trusted
	// candidate builder no longer supports headers or credentials.
	var crafted map[string]any
	if _, err := plist.Unmarshal(profile, &crafted); err != nil {
		t.Fatal(err)
	}
	crafted["PayloadContent"].([]any)[0].(map[string]any)["AdditionalHTTPHeaderFields"] = map[string]string{"Proxy-Authorization": "Bearer " + secret}
	profile, err = plist.Marshal(crafted, plist.XMLFormat)
	if err != nil {
		t.Fatal(err)
	}
	command := InstallProfileCommandPlist(profile)
	var logs bytes.Buffer
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(oldLogger)
	// No database or NanoMDM server exists. All paths must stop before I/O,
	// including retry/raw delivery and the lowest-level persistence function.
	for _, identifier := range []string{relayconfig.Identifier, "", "com.other.profile"} {
		if _, err := enqueueCommand(context.Background(), device.ID, "enrollment", command, CommandPurposeInstallProfile, identifier); err != errRelayDeliveryBlocked {
			t.Fatalf("enqueue gate: %v", err)
		}
		if _, err := insertQueuedCommandWithExecutor(context.Background(), nil, device.ID, "enrollment", uuid.New(), command, CommandPurposeInstallProfile, identifier); err != errRelayDeliveryBlocked {
			t.Fatalf("persistence gate: %v", err)
		}
	}
	if _, err := nanoEnqueueRaw(context.Background(), "enrollment", command); err != errRelayDeliveryBlocked {
		t.Fatalf("raw gate: %v", err)
	}
	if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), string(command)) {
		t.Fatal("secret logged")
	}
	if strings.Contains(errRelayDeliveryBlocked.Error(), secret) {
		t.Fatal("secret in exception")
	}
}

func TestRelayGateUsesDecodedPayloadNotCallerLabel(t *testing.T) {
	for _, format := range []int{plist.XMLFormat, plist.BinaryFormat} {
		payload, err := plist.Marshal(map[string]any{"PayloadIdentifier": "com.unrelated", "PayloadContent": []any{map[string]any{"PayloadType": relayconfig.PayloadType}}}, format)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkRelayCommandGate(InstallProfileCommandPlist(payload), "com.unrelated"); err != errRelayDeliveryBlocked {
			t.Fatal(err)
		}
	}
	if err := checkRelayCommandGate(InstallProfileCommandPlist([]byte("opaque-secret")), ""); err != errOpaqueProfileCommand {
		t.Fatal(err)
	}
	if err := checkRelayCommandGate([]byte("malformed-secret"), ""); err != errOpaqueProfileCommand {
		t.Fatal(err)
	}
}

func TestRelayGatePreservesRepairAndExistingCommands(t *testing.T) {
	for _, command := range [][]byte{RemoveProfileCommandPlist(relayconfig.Identifier), ProfileListCommandPlist(), DeviceInformationCommandPlist(), DeviceLockCommandPlist("test", ""), InstalledApplicationListCommandPlist()} {
		if err := checkRelayCommandGate(command, relayconfig.Identifier); err != nil {
			t.Fatal(err)
		}
	}
	payload, err := plist.Marshal(map[string]any{"PayloadType": "Configuration", "PayloadIdentifier": "com.vidi.other", "PayloadContent": []any{map[string]any{"PayloadType": "com.apple.wifi.managed"}}}, plist.XMLFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkRelayCommandGate(InstallProfileCommandPlist(payload), "com.vidi.other"); err != nil {
		t.Fatal(err)
	}
	if len(desiredProfiles()) != 2 || relayInfrastructureReady() {
		t.Fatal("Relay must be registered but require real infrastructure")
	}
}
