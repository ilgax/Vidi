package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const runnerHealthTestKey = "runner-health-test-key-0123456789abcdef"

func testRunnerHealth(percent int, at time.Time) runnerHealth {
	work := int64(500)
	return runnerHealth{RunnerName: "Vidi Test Runner", Hostname: "runner-1", Filesystem: "/", TotalBytes: 10000,
		UsedBytes: int64(percent) * 100, FreeBytes: int64(100-percent) * 100, UsedPercent: percent,
		RunnerWorkBytes: &work, RunnerWorkStatus: "measured", CleanupLevel: "aged", CleanupAttempted: true,
		CleanupSucceeded: true, CleanupStatus: "succeeded", FreeBytesBeforeCleanup: 100,
		FreeBytesAfterCleanup: int64(100-percent) * 100, ObservedAt: at}
}

func TestRunnerHealthAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name, key, auth string
		status          int
	}{
		{"missing key", "", "Bearer " + runnerHealthTestKey, 503},
		{"weak key", "short", "Bearer short", 503},
		{"missing auth", runnerHealthTestKey, "", 401},
		{"bad auth", runnerHealthTestKey, "Bearer wrong", 401},
		{"other credentials", runnerHealthTestKey, "Basic " + runnerHealthTestKey, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RUNNER_HEALTH_AUTH_KEY", tc.key)
			r := httptest.NewRequest("POST", "/api/internal/runner-health", strings.NewReader("{}"))
			r.Header.Set("Authorization", tc.auth)
			w := httptest.NewRecorder()
			HandleRunnerHealth(w, r)
			require.Equal(t, tc.status, w.Code)
		})
	}
}

func TestRunnerHealthRejectsUnsafePayloads(t *testing.T) {
	t.Setenv("RUNNER_HEALTH_AUTH_KEY", runnerHealthTestKey)
	now := time.Now().UTC()
	raw, err := json.Marshal(testRunnerHealth(80, now))
	require.NoError(t, err)
	for name, body := range map[string]string{
		"malformed": "{", "null": "null", "array": "[]", "missing": "{}",
		"oversized": `{"runner_name":"` + strings.Repeat("x", 9000) + `"}`,
		"trailing":  string(raw) + `{}`, "duplicate": strings.Replace(string(raw), `"used_percent":80`, `"used_percent":80,"used_percent":20`, 1),
		"arbitrary type":     strings.Replace(string(raw), `"runner_name":`, `"type":"mdm_removed","runner_name":`, 1),
		"missing zero field": strings.Replace(string(raw), `"used_percent":80,`, "", 1),
		"null number":        strings.Replace(string(raw), `"used_percent":80`, `"used_percent":null`, 1),
		"case alias":         strings.Replace(string(raw), `"used_percent":80`, `"USED_PERCENT":80`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/internal/runner-health", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+runnerHealthTestKey)
			w := httptest.NewRecorder()
			HandleRunnerHealth(w, r)
			status := 400
			if name == "oversized" {
				status = 413
			}
			require.Equal(t, status, w.Code, w.Body.String())
		})
	}
	for name, mutate := range map[string]func(*runnerHealth){
		"stale":                 func(h *runnerHealth) { h.ObservedAt = now.Add(-31 * time.Minute) },
		"future":                func(h *runnerHealth) { h.ObservedAt = now.Add(3 * time.Minute) },
		"no time":               func(h *runnerHealth) { h.ObservedAt = time.Time{} },
		"bad name":              func(h *runnerHealth) { h.RunnerName = "runner\nsecret" },
		"long name":             func(h *runnerHealth) { h.RunnerName = strings.Repeat("a", 81) },
		"name spaces":           func(h *runnerHealth) { h.RunnerName += " " },
		"bad host":              func(h *runnerHealth) { h.Hostname = "https://user:pass@host" },
		"unsafe path":           func(h *runnerHealth) { h.Filesystem = "/user:password@disk" },
		"negative":              func(h *runnerHealth) { h.UsedBytes = -1 },
		"above100":              func(h *runnerHealth) { h.UsedPercent = 101 },
		"below0":                func(h *runnerHealth) { h.UsedPercent = -1 },
		"zero total":            func(h *runnerHealth) { h.TotalBytes = 0 },
		"impossible free":       func(h *runnerHealth) { h.FreeBytes = h.TotalBytes },
		"negative work":         func(h *runnerHealth) { n := int64(-1); h.RunnerWorkBytes = &n },
		"missing measured work": func(h *runnerHealth) { h.RunnerWorkBytes = nil },
		"unsafe cleanup":        func(h *runnerHealth) { h.CleanupLevel = "volumes" },
		"raw status":            func(h *runnerHealth) { h.CleanupStatus = "arbitrary command output" },
		"inconsistent result":   func(h *runnerHealth) { h.CleanupSucceeded = false },
	} {
		t.Run(name, func(t *testing.T) {
			h := testRunnerHealth(80, now)
			mutate(&h)
			require.False(t, h.valid(now))
			body, e := json.Marshal(h)
			require.NoError(t, e)
			r := httptest.NewRequest("POST", "/api/internal/runner-health", strings.NewReader(string(body)))
			r.Header.Set("Authorization", "Bearer "+runnerHealthTestKey)
			w := httptest.NewRecorder()
			HandleRunnerHealth(w, r)
			require.Equal(t, 400, w.Code)
		})
	}
}

func TestRunnerHealthCatalogPolicy(t *testing.T) {
	c := incidentCatalog[runnerDiskPressure]
	require.Equal(t, "dev", c.Audience)
	require.Equal(t, "system", c.Component)
	require.True(t, c.Wired)
	require.Zero(t, c.Stability)
	require.Zero(t, c.WarningAfter)
	require.False(t, c.Configurable)
	for _, impact := range []bool{false, true} {
		severity, attention := incidentDecision(c, 0, impact, false, 1)
		require.True(t, attention)
		if impact {
			require.Equal(t, "critical", severity)
		} else {
			require.Equal(t, "warning", severity)
		}
	}
}

func testRunnerHealthV2(mode string, freeGiB int64) runnerHealth {
	version := 2
	h := testRunnerHealth(60, time.Now().UTC())
	h.SchemaVersion, h.HostMode, h.RegisteredRunnerCount = &version, mode, 2
	h.TotalBytes = 50 << 30
	h.UsedBytes = 30 << 30
	h.FreeBytes = freeGiB << 30
	h.FreeBytesAfterCleanup = h.FreeBytes
	h.CleanupLevel, h.CleanupAttempted, h.CleanupSucceeded, h.CleanupStatus = "none", false, false, "not_needed"
	h.RunnerToolcacheStatus, h.RunnerUpdateStatus, h.RunnerDiagStatus = "unavailable", "unavailable", "unavailable"
	h.DockerTotalStatus, h.DockerReclaimableStatus, h.JournalStatus = "unavailable", "unavailable", "unavailable"
	return h
}

func TestRunnerHealthV2PolicyAndValidation(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		mode                       string
		free                       int64
		healthy, warning, critical bool
	}{
		{"dedicated", 13, true, false, false},
		{"dedicated", 11, false, false, false},
		{"dedicated", 7, false, true, false},
		{"dedicated", 4, false, true, true},
		{"shared", 16, true, false, false},
		{"shared", 14, false, false, false},
		{"shared", 9, false, true, false},
		{"shared", 6, false, true, true},
	} {
		h := testRunnerHealthV2(tc.mode, tc.free)
		require.True(t, h.valid(now), "%+v", tc)
		healthy, warning, critical := runnerDiskPolicy(h)
		require.Equal(t, tc.healthy, healthy)
		require.Equal(t, tc.warning, warning)
		require.Equal(t, tc.critical, critical)
	}
	legacy := testRunnerHealth(75, now)
	require.True(t, legacy.valid(now))
	_, warning, critical := runnerDiskPolicy(legacy)
	require.False(t, warning)
	require.False(t, critical)
	bad := testRunnerHealthV2("personal", 11)
	require.False(t, bad.valid(now))
	bad = testRunnerHealthV2("shared", 11)
	bad.SchemaVersion = new(int)
	require.False(t, bad.valid(now))
	bad = testRunnerHealthV2("shared", 11)
	bad.DockerTotalStatus = "measured"
	require.False(t, bad.valid(now))
	bad = testRunnerHealthV2("shared", 11)
	value := int64(-1)
	bad.RunnerUpdateBytes, bad.RunnerUpdateStatus = &value, "measured"
	require.False(t, bad.valid(now))
}

func TestExpectedRunnerHostsValidation(t *testing.T) {
	hosts, err := expectedRunnerHosts("racknerd-b91a97f,cynicalvm,nexum")
	require.NoError(t, err)
	require.Len(t, hosts, 3)
	for _, bad := range []string{"a,,b", "a,a", " leading", "trailing ", "a..b", "-bad", "bad-", "bad/host"} {
		_, err = expectedRunnerHosts(bad)
		require.Error(t, err, bad)
	}
}
