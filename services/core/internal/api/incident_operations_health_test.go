package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func operationsReportFixture(now time.Time, role string) operationsHealthReport {
	seconds := float64(now.Unix())
	zero := 0.0
	host := operationsHealthHost{ID: uuid.NewString(), Role: role}
	add := func(kind, key string) {
		check := operationsHealthCheck{Kind: kind, Key: key, Status: "healthy", Observed: &seconds}
		if kind == "capacity" {
			check.Percent = &zero
		}
		host.Checks = append(host.Checks, check)
	}
	for _, key := range []string{"heartbeat", "observations"} {
		add("worker", key)
	}
	for _, key := range []string{"disk", "memory", "swap", "cpu", "inodes"} {
		add("capacity", key)
	}
	if role == "production" {
		for _, key := range []string{"admin", "core", "dns", "mdm", "proxy", "postgres", "relay"} {
			add("service", key)
		}
		for _, key := range []string{"vidi-backup.timer", "vidi-backup-request.timer", "vidi-backup-watchdog.timer"} {
			add("timer", key)
		}
	} else {
		add("timer", "vidi-backup-verify.timer")
	}
	return operationsHealthReport{Format: 1, Generated: seconds, Hosts: []operationsHealthHost{host}}
}

func TestOperationsHealthFileValidation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	report := operationsReportFixture(now, "production")
	require.True(t, report.valid(now))
	raw, err := json.Marshal(report)
	require.NoError(t, err)
	for _, body := range []string{
		strings.Replace(string(raw), `"format":1`, `"format":1,"format":1`, 1),
		strings.Replace(string(raw), `"format":1`, `"format":1,"token":"unexpected"`, 1),
		strings.Replace(string(raw), `"status":"healthy"`, `"status":"healthy","status":"failure"`, 1),
		string(raw) + "{}", strings.Repeat(" ", operationsHealthLimit+1),
	} {
		path := filepath.Join(t.TempDir(), "health.json")
		require.NoError(t, os.WriteFile(path, []byte(body), 0600))
		_, err = readOperationsHealth(path, now)
		require.Error(t, err)
	}
	path := filepath.Join(t.TempDir(), "health.json")
	require.NoError(t, os.WriteFile(path, raw, 0600))
	loaded, err := readOperationsHealth(path, now)
	require.NoError(t, err)
	require.Equal(t, report, *loaded)
	_, err = readOperationsHealth(path, now.Add(121*time.Second))
	require.Error(t, err)
	_, err = readOperationsHealth(path, now.Add(-time.Second))
	require.Error(t, err)
	report.Hosts[0].Checks = report.Hosts[0].Checks[1:]
	require.False(t, report.valid(now))
}
