package api

import (
	"encoding/json"
	"testing"
	"time"
)

func withSavedRuntimeSettings(t *testing.T, values map[string]any) {
	t.Helper()
	saved := map[string]json.RawMessage{}
	for key, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		saved[key] = raw
	}
	previous := savedRuntimeSettings.Load()
	savedRuntimeSettings.Store(&saved)
	t.Cleanup(func() { savedRuntimeSettings.Store(previous) })
}

func TestRuntimeSettingsPreferSavedValuesOverEnvironment(t *testing.T) {
	t.Setenv("MAX_WS_CONNS_PER_TEACHER", "9")
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Berlin")
	withSavedRuntimeSettings(t, map[string]any{
		"MAX_WS_CONNS_PER_TEACHER":     7,
		"DNS_SILENCE_MINUTES":          30,
		"DEVICE_OFFLINE_HOURS":         12,
		"SCHOOL_TIMEZONE":              "Asia/Tokyo",
		"RUNNER_HEALTH_EXPECTED_HOSTS": "alpha,beta",
	})
	if got := maxWSConnsPerTeacher(); got != 7 {
		t.Fatalf("connections = %d, want 7", got)
	}
	if got := dnsSilenceDuration(); got != 30*time.Minute {
		t.Fatalf("silence = %v", got)
	}
	if got := deviceOfflineDuration(); got != 12*time.Hour {
		t.Fatalf("offline = %v", got)
	}
	if got := schoolLocation().String(); got != "Asia/Tokyo" {
		t.Fatalf("timezone = %s", got)
	}
	if got := expectedRunnerHostsSetting(); got != "alpha,beta" {
		t.Fatalf("hosts = %s", got)
	}
}

func TestRuntimeSettingsFallBackToEnvironmentForUnusableValues(t *testing.T) {
	t.Setenv("MAX_WS_CONNS_PER_TEACHER", "9")
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Berlin")
	t.Setenv("RUNNER_HEALTH_EXPECTED_HOSTS", "gamma")
	withSavedRuntimeSettings(t, map[string]any{
		"MAX_WS_CONNS_PER_TEACHER":     2.5,
		"DNS_SILENCE_MINUTES":          "thirty",
		"SCHOOL_TIMEZONE":              "Mars/Base",
		"RUNNER_HEALTH_EXPECTED_HOSTS": "bad host",
	})
	if got := maxWSConnsPerTeacher(); got != 9 {
		t.Fatalf("connections = %d, want environment 9", got)
	}
	if got := dnsSilenceDuration(); got != dnsSilenceThresholdDefault {
		t.Fatalf("silence = %v, want default", got)
	}
	if got := schoolLocation().String(); got != "Europe/Berlin" {
		t.Fatalf("timezone = %s, want environment", got)
	}
	if got := expectedRunnerHostsSetting(); got != "gamma" {
		t.Fatalf("hosts = %s, want environment", got)
	}
}

func TestSentrySettingsUseSavedValues(t *testing.T) {
	withSavedRuntimeSettings(t, map[string]any{"SENTRY_ENVIRONMENT": "staging", "SENTRY_TRACES_SAMPLE_RATE": 0.5})
	if environment, rate := SentrySettings("production", 0.1); environment != "staging" || rate != 0.5 {
		t.Fatalf("got %s %v", environment, rate)
	}
	withSavedRuntimeSettings(t, map[string]any{"SENTRY_TRACES_SAMPLE_RATE": 3})
	if environment, rate := SentrySettings("production", 0.1); environment != "production" || rate != 0.1 {
		t.Fatalf("got %s %v", environment, rate)
	}
}
