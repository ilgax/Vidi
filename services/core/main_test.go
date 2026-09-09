package main

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestValidateRequiredSecret(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		value string
		want  bool
	}{
		{name: "valid", value: "safe-secret", want: true},
		{name: "blank", value: "   "},
		{name: "short", value: "short"},
		{name: "known default", value: "ChangeThisInProduction"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRequiredSecret("TEST_SECRET", tt.value)
			if (err == nil) != tt.want {
				t.Fatalf("validateRequiredSecret() error = %v, want success %v", err, tt.want)
			}
		})
	}
}

func TestCompliancePreflightProcess(t *testing.T) {
	if os.Getenv("VIDI_TEST_PREFLIGHT_PROCESS") == "1" {
		os.Args = []string{"vidi-core", "--compliance-preflight"}
		main()
		return
	}
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	valid := `{"current":"` + key + `","retained":"` + key + `"}`
	for _, tc := range []struct {
		name, active, ring string
		valid              bool
	}{
		{"valid with retained key", "current", valid, true},
		{"empty active", "", valid, false},
		{"missing keyring", "current", "", false},
		{"invalid JSON", "current", "SECRET_INVALID_JSON", false},
		{"null", "current", "null", false},
		{"array", "current", "[]", false},
		{"absent active version", "missing", valid, false},
		{"bad base64", "current", `{"current":"SECRET_INVALID_BASE64"}`, false},
		{"short AES key", "current", `{"current":"c2hvcnQ="}`, false},
		{"bad retained key", "current", `{"current":"` + key + `","retained":""}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, binary, "-test.run=^TestCompliancePreflightProcess$")
			// No database, NanoMDM, Firebase or telemetry configuration. Any normal
			// startup would fail; this exercises the actual main() early exit.
			cmd.Env = []string{"VIDI_TEST_PREFLIGHT_PROCESS=1", "IOS_COMPLIANCE_ACTIVE_KEY=" + tc.active, "IOS_COMPLIANCE_KEYS=" + tc.ring}
			output, err := cmd.CombinedOutput()
			if (err == nil) != tc.valid || ctx.Err() != nil {
				t.Fatalf("preflight error=%v output=%s", err, output)
			}
			if strings.Contains(string(output), key) || strings.Contains(string(output), "SECRET_") {
				t.Fatal("preflight disclosed key material")
			}
		})
	}
}
