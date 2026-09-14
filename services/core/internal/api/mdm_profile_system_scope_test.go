package api

import (
	"testing"

	"github.com/google/uuid"
)

func TestGenerateProfileXMLUsesSystemScopeAndExplicitDNSActivation(t *testing.T) {
	resetMdmProfileEnv()

	var profile struct {
		PayloadType    string
		PayloadScope   string
		PayloadContent []map[string]any
	}
	body := []byte(generateProfileXML(uuid.New(), "Test Student", []byte("fake-p12-data"), "en"))
	if err := plistUnmarshal(body, &profile); err != nil {
		t.Fatalf("profile XML is not a plist: %v", err)
	}
	if profile.PayloadType != "Configuration" {
		t.Fatalf("PayloadType = %q, want Configuration", profile.PayloadType)
	}
	if profile.PayloadScope != "System" {
		t.Fatalf("PayloadScope = %q, want System", profile.PayloadScope)
	}

	for _, payload := range profile.PayloadContent {
		if payload["PayloadType"] != "com.apple.dnsSettings.managed" {
			continue
		}

		dnsSettings, ok := payload["DNSSettings"].(map[string]any)
		if !ok {
			t.Fatalf("DNSSettings = %#v, want dictionary", payload["DNSSettings"])
		}
		addresses, ok := dnsSettings["ServerAddresses"].([]any)
		if !ok || len(addresses) != 1 || addresses[0] != "23.94.105.198" {
			t.Fatalf("ServerAddresses = %#v, want [23.94.105.198]", dnsSettings["ServerAddresses"])
		}

		rules, ok := payload["OnDemandRules"].([]any)
		if !ok || len(rules) != 1 {
			t.Fatalf("OnDemandRules = %#v, want one catch-all rule", payload["OnDemandRules"])
		}
		rule, ok := rules[0].(map[string]any)
		if !ok || rule["Action"] != "Connect" {
			t.Fatalf("OnDemandRules[0] = %#v, want Action=Connect", rules[0])
		}
		return
	}
	t.Fatal("profile is missing com.apple.dnsSettings.managed payload")
}
