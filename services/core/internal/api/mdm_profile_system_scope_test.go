package api

import (
	"testing"

	"github.com/google/uuid"
)

func TestGenerateProfileXMLUsesSystemScopeWithoutOnDemandRules(t *testing.T) {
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
		if _, exists := payload["OnDemandRules"]; exists {
			t.Fatal("production DNS payload must not add OnDemandRules; System scope is the proven reboot fix")
		}
		return
	}
	t.Fatal("profile is missing com.apple.dnsSettings.managed payload")
}
