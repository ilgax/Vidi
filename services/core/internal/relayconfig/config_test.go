package relayconfig

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"howett.net/plist"
)

func testDevice(version string) Device {
	return Device{ID: uuid.MustParse("8bac874c-55d4-4014-85d0-1ab35b58cbcc"), OSVersion: version,
		HasDeviceInformation: true, Override: Inherit,
		IdentityRevision: "pending"}
}

func TestOSModesAndAuthoritativeEvidence(t *testing.T) {
	for _, tc := range []struct {
		version string
		mode    Mode
	}{
		{"16.7.12", Unsupported}, {"17.0", Weaker}, {"18.6.2", Weaker}, {"25.9", Weaker},
		{"26", Strict}, {"26.0.1", Strict}, {"27.1", Strict}, {"", Unknown},
		{"iPadOS 26", Unknown}, {"26.beta", Unknown}, {"+26", Unknown}, {"26.0.1.2", Unknown},
		{"0", Unknown}, {" 26.0", Unknown},
	} {
		t.Run(tc.version, func(t *testing.T) {
			d, err := Resolve(testDevice(tc.version), Config{})
			if err != nil || d.Mode != tc.mode {
				t.Fatalf("mode=%s err=%v", d.Mode, err)
			}
		})
	}
	device := testDevice("26.0")
	device.HasDeviceInformation = false
	d, err := Resolve(device, Config{})
	if err != nil || d.Mode != Unknown || d.OSVersion != "" {
		t.Fatal("untrusted OS was used")
	}
	for _, override := range []Override{Inherit, Enabled, Disabled} {
		device := testDevice("18.6")
		device.Override = override
		d, err := Resolve(device, Config{})
		if err != nil {
			t.Fatal(err)
		}
		if override == Disabled && d.Mode != DisabledMode || override != Disabled && d.Mode != Weaker {
			t.Fatal(d.Mode)
		}
	}
	device = testDevice("16.7")
	device.Override = Enabled
	d, _ = Resolve(device, Config{})
	if d.Mode != Unsupported {
		t.Fatal("override bypassed OS support")
	}
	device.Override = "teacher-supplied-value"
	if _, err := Resolve(device, Config{}); err == nil {
		t.Fatal("invalid override")
	}
}

func TestExclusionValidationAndSuffixBoundaries(t *testing.T) {
	exclusions, err := (Config{AdditionalExcludedDomains: []string{"  LOGIN.APPLE.COM. ", "login.apple.com", "umitylmz.com"}}).Exclusions()
	if err != nil || len(exclusions) != 5 {
		t.Fatalf("%v %v", exclusions, err)
	}
	for _, host := range []string{"umitylmz.com", "panel.umitylmz.com", "mdm.umitylmz.com", "dns.umitylmz.com", "future.umitylmz.com", "vidi.ilgax.dev", "ops.vidi.ilgax.dev", "relay.vidi.ilgax.dev", "panel.vidi.ilgax.dev", "api.push.apple.com", "captive.apple.com"} {
		if !Excludes(host, exclusions) {
			t.Errorf("missing exclusion %s", host)
		}
	}
	for _, host := range []string{"notumitylmz.com", "umitylmz.com.evil.test", "notvidi.ilgax.dev", "vidi.ilgax.dev.evil.test", "apple.com", "icloud.com", "apps.apple.com", "192.0.2.1"} {
		if Excludes(host, exclusions) {
			t.Errorf("overbroad exclusion %s", host)
		}
	}
	for _, invalid := range []string{"", "https://example.com", "example.com/path", "example.com:443", "example.com?q=x", "example.com#x", "192.0.2.1", "2001:db8::1", "[::1]", "*.apple.com", "apple.com", "ICLOUD.COM.", ".apple.com", "localhost", "foo..com", "-foo.com", "foo-.com", "foo_com.test", "exämple.com", "127.1", "999.999.999.999", "com", "example.com\r\nx-header: x", strings.Repeat("a", 64) + ".com"} {
		if _, err := (Config{AdditionalExcludedDomains: []string{invalid}}).Exclusions(); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	tooMany := make([]string, MaxAdditionalExclusions+1)
	for i := range tooMany {
		tooMany[i] = "valid.example"
	}
	if _, err := (Config{AdditionalExcludedDomains: tooMany}).Exclusions(); err == nil {
		t.Fatal("unbounded list")
	}
	large := make([]string, 32)
	for i := range large {
		large[i] = strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + ".example"
	}
	if _, err := (Config{AdditionalExcludedDomains: large}).Exclusions(); err == nil {
		t.Fatal("unbounded bytes")
	}
}

func TestCanonicalRelayEndpointAndMandatoryVidiRoots(t *testing.T) {
	const canonical = "https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/"
	if Endpoint != canonical {
		t.Fatalf("Endpoint = %q, want %q", Endpoint, canonical)
	}

	exclusions, err := (Config{}).Exclusions()
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"umitylmz.com", "vidi.ilgax.dev", "push.apple.com", "captive.apple.com"} {
		if !IsMandatoryExclusion(root) {
			t.Fatalf("%s is not a mandatory exclusion", root)
		}
		if !Excludes(root, exclusions) {
			t.Fatalf("%s is not excluded", root)
		}
	}
	for _, host := range []string{"panel.umitylmz.com", "mdm.umitylmz.com", "dns.umitylmz.com", "vidi.ilgax.dev", "ops.vidi.ilgax.dev", "relay.vidi.ilgax.dev"} {
		if !Excludes(host, exclusions) {
			t.Fatalf("%s is not excluded", host)
		}
	}
	for _, host := range []string{"notumitylmz.com", "notvidi.ilgax.dev"} {
		if Excludes(host, exclusions) {
			t.Fatalf("%s must not be excluded", host)
		}
	}

	// The retired hostname template and every arbitrary endpoint stay rejected.
	for _, endpoint := range []string{
		"https://relay.umitylmz.com/.well-known/masque/udp/{target_host}/{target_port}/",
		"http://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/",
		"https://relay.vidi.ilgax.dev/",
		"https://relay.vidi.ilgax.dev/?secret=1",
		"https://evil.example/",
	} {
		if _, err := Resolve(testDevice("18.6"), Config{RelayEndpoint: endpoint}); err == nil {
			t.Fatalf("unsafe endpoint accepted: %s", endpoint)
		}
	}
	if _, err := Resolve(testDevice("18.6"), Config{RelayEndpoint: canonical}); err != nil {
		t.Fatalf("canonical endpoint rejected: %v", err)
	}
}

func TestDesiredRevisionTracksAllConfigurationInputs(t *testing.T) {
	base, _ := Resolve(testDevice("18.6"), Config{})
	for _, change := range []func(*Device){
		func(d *Device) { d.OSVersion = "26.0" },
		func(d *Device) { d.Override = Disabled },
		func(d *Device) { d.Override = Enabled },
		func(d *Device) { d.ID = uuid.New() },
		func(d *Device) { d.IdentityRevision = "future-reviewed-identity" },
	} {
		device := testDevice("18.6")
		change(&device)
		desired, err := Resolve(device, Config{})
		if err != nil || desired.Revision() == base.Revision() || desired.PayloadUUID() == base.PayloadUUID() {
			t.Fatal("desired revision did not change")
		}
	}
	one, _ := Resolve(testDevice("18.6"), Config{AdditionalExcludedDomains: []string{"login.apple.com", "example.com"}})
	two, _ := Resolve(testDevice("18.6"), Config{AdditionalExcludedDomains: []string{"EXAMPLE.COM.", "login.apple.com", "example.com"}})
	if one.Revision() != two.Revision() || one.Revision() == base.Revision() {
		t.Fatal("noncanonical revision")
	}
}

func TestProfileSchemaWholeDeviceAndStrictVersionKeys(t *testing.T) {
	for _, version := range []string{"17.0", "18.0", "25.0", "26.0", "27.0"} {
		t.Run(version, func(t *testing.T) {
			desired, _ := Resolve(testDevice(version), Config{})
			data, err := BuildCandidate(desired)
			if err != nil {
				t.Fatal(err)
			}
			var profile map[string]any
			if _, err := plist.Unmarshal(data, &profile); err != nil {
				t.Fatal(err)
			}
			if profile["PayloadIdentifier"] != Identifier || profile["PayloadUUID"] != desired.PayloadUUID() {
				t.Fatal("profile identity")
			}
			children := profile["PayloadContent"].([]any)
			if len(children) != 1 {
				t.Fatal("must be a separate Relay-only profile")
			}
			child := children[0].(map[string]any)
			if child["PayloadType"] != PayloadType {
				t.Fatal("wrong payload")
			}
			for _, key := range []string{"UIToggleEnabled", "AllowDNSFailover"} {
				value, found := child[key]
				if desired.Mode == Strict {
					if !found || value != false {
						t.Fatal(key)
					}
				} else if found {
					t.Fatal("26-only key on older OS")
				}
			}
			for _, forbidden := range []string{"MatchDomains", "MatchFQDNs", "PayloadCertificateUUID", "com.apple.mdm", "com.apple.security.pkcs12", "com.apple.dnsSettings.managed", "RawPublicKeys"} {
				if strings.Contains(string(data), forbidden) {
					t.Fatalf("unexpected %s", forbidden)
				}
			}
			relays := child["Relays"].([]any)
			if len(relays) != 1 {
				t.Fatal("transport URLs belong in one relay, not two chained relays")
			}
			relay := relays[0].(map[string]any)
			if relay["HTTP3RelayURL"] != Endpoint || relay["HTTP2RelayURL"] != nil {
				t.Fatal("transport URL")
			}
			if relay["AdditionalHTTPHeaderFields"] != nil {
				t.Fatal("persistent bearer workaround")
			}
		})
	}
	for _, version := range []string{"", "16.0"} {
		d, _ := Resolve(testDevice(version), Config{})
		if _, err := BuildCandidate(d); err == nil {
			t.Fatal("unsupported profile generated")
		}
	}
}

func TestCandidateCannotOmitEscapePathOrForgeStrictMode(t *testing.T) {
	for _, change := range []func(*Desired){
		func(d *Desired) { d.Exclusions = []string{"captive.apple.com"} },
		func(d *Desired) { d.Mode = Strict },
		func(d *Desired) { d.Endpoint = "https://other.example" },
	} {
		d, _ := Resolve(testDevice("18.0"), Config{})
		change(&d)
		if _, err := BuildCandidate(d); err == nil {
			t.Fatal("unsafe candidate generated")
		}
	}
}

func TestProfileListPlanningUpgradeRemovalAndGate(t *testing.T) {
	now := time.Now().UTC()
	old, _ := Resolve(testDevice("18.6"), Config{})
	upgraded, _ := Resolve(testDevice("26.0"), Config{})
	observation := Observation{ReportedAt: now, Installed: true, PayloadIdentifier: Identifier, PayloadUUID: old.PayloadUUID()}
	if PlanCandidate(old, observation, now) != Current || PlanCandidate(upgraded, observation, now) != Install {
		t.Fatal("upgrade planning")
	}
	if DeliveryAction(upgraded, observation, now, false) != Blocked {
		t.Fatal("rollout enabled")
	}
	disabledDevice := testDevice("26.0")
	disabledDevice.Override = Disabled
	disabled, _ := Resolve(disabledDevice, Config{})
	if DeliveryAction(disabled, observation, now, false) != Remove {
		t.Fatal("removal must remain possible")
	}
	observation.Pending = true
	if PlanCandidate(disabled, observation, now) != Wait {
		t.Fatal("concurrent removal")
	}
	observation.Pending = false
	for _, reportTime := range []time.Time{{}, now.Add(-16 * time.Minute), now.Add(time.Minute)} {
		observation.ReportedAt = reportTime
		if PlanCandidate(upgraded, observation, now) != Wait {
			t.Fatal("untrusted ProfileList evidence")
		}
	}
	observation = Observation{ReportedAt: now}
	if PlanCandidate(upgraded, observation, now) != Install {
		t.Fatal("missing profile")
	}
	unknown, _ := Resolve(testDevice(""), Config{})
	if PlanCandidate(unknown, observation, now) != Wait {
		t.Fatal("unknown OS guessed")
	}
}

func TestCanaryAndFleetRuntime(t *testing.T) {
	off, on := false, true
	device := testDevice("18.6")
	disabled, _ := Resolve(device, Config{FleetEnabled: &off})
	if disabled.Mode != FleetDisabled {
		t.Fatal(disabled)
	}
	device.Override = Enabled
	canary, _ := Resolve(device, Config{FleetEnabled: &off})
	if canary.Mode != Weaker {
		t.Fatal(canary)
	}
	device.Override = Disabled
	disabled, _ = Resolve(device, Config{FleetEnabled: &on})
	if disabled.Mode != DisabledMode {
		t.Fatal(disabled)
	}
	device.Override = Inherit
	fleet, _ := Resolve(device, Config{FleetEnabled: &on})
	if fleet.Revision() == disabled.Revision() {
		t.Fatal("fleet change not fingerprinted")
	}
	for _, endpoint := range []string{"http://relay.vidi.ilgax.dev", "https://evil.example/", "https://relay.vidi.ilgax.dev/?secret=1", "https://relay.umitylmz.com/.well-known/masque/udp/{target_host}/{target_port}/"} {
		if _, err := Resolve(device, Config{RelayEndpoint: endpoint}); err == nil {
			t.Fatal("unsafe endpoint")
		}
	}
}

func TestCertificateLifetimeBounds(t *testing.T) {
	for _, c := range []Config{{CertificateDays: 6}, {CertificateDays: 91}, {CertificateDays: 30, RenewBeforeDays: 15}, {CertificateDays: 7, RenewBeforeDays: 7}, {CertificateDays: 30, RenewBeforeDays: -1}} {
		if _, _, err := c.Lifetime(); err == nil {
			t.Fatal("unsafe certificate lifetime accepted")
		}
	}
	days, renew, err := (Config{}).Lifetime()
	if err != nil || days != 30 || renew != 7 {
		t.Fatal("unexpected certificate defaults")
	}
	days, renew, err = (Config{CertificateDays: 7, RenewBeforeDays: 1}).Lifetime()
	if err != nil || days != 7 || renew != 1 {
		t.Fatal("bounded runtime lifetime rejected")
	}
}
