package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestConfigurationPreflightProcess(t *testing.T) {
	if os.Getenv("VIDI_TEST_CONFIGURATION_PREFLIGHT") == "1" {
		os.Args = []string{"vidi-core", "--configuration-preflight"}
		main()
		return
	}
	for _, tc := range []struct {
		name, zone, required, credentials string
		valid                             bool
	}{
		{"optional", "Europe/Istanbul", "false", "private-invalid-canary", true},
		{"missing required credentials", "UTC", "true", "", false},
		{"malformed required credentials", "UTC", "true", "private-invalid-canary", false},
		{"invalid timezone", "private-invalid-canary", "false", "", false},
		{"invalid requirement", "UTC", "private-invalid-canary", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, binary, "-test.run=^TestConfigurationPreflightProcess$")
			// No database or signing keys: normal startup cannot pass this fixture.
			cmd.Env = []string{"VIDI_TEST_CONFIGURATION_PREFLIGHT=1", "SCHOOL_TIMEZONE=" + tc.zone, "PLAY_INTEGRITY_REQUIRED=" + tc.required, "PLAY_INTEGRITY_CREDENTIALS_JSON=" + tc.credentials}
			output, err := cmd.CombinedOutput()
			if (err == nil) != tc.valid || ctx.Err() != nil {
				t.Fatalf("error=%v output=%s", err, output)
			}
			if strings.Contains(string(output), "private-") {
				t.Fatal("configuration material disclosed")
			}
			if tc.valid && !strings.Contains(string(output), "vidi-configuration-preflight-v1") {
				t.Fatal("missing preflight result")
			}
		})
	}
}
