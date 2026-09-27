package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const runnerDiskPressure = "runner_disk_pressure"

var runnerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,79}$`)
var runnerHostnamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
var runnerFilesystemPattern = regexp.MustCompile(`^/[A-Za-z0-9/_.-]{0,127}$`)

// runnerHealth contains observations only: callers cannot select incident policy,
// audience, identity keys, severity, recipients or lifecycle actions.
type runnerHealth struct {
	SchemaVersion           *int      `json:"schema_version,omitempty"`
	HostMode                string    `json:"host_mode,omitempty"`
	RegisteredRunnerCount   int       `json:"registered_runner_count,omitempty"`
	RunnerName              string    `json:"runner_name"`
	Hostname                string    `json:"hostname"`
	Filesystem              string    `json:"filesystem"`
	TotalBytes              int64     `json:"total_bytes"`
	UsedBytes               int64     `json:"used_bytes"`
	FreeBytes               int64     `json:"free_bytes"`
	UsedPercent             int       `json:"used_percent"`
	RunnerWorkBytes         *int64    `json:"runner_work_bytes"`
	RunnerWorkStatus        string    `json:"runner_work_status"`
	RunnerToolcacheBytes    *int64    `json:"runner_toolcache_bytes,omitempty"`
	RunnerToolcacheStatus   string    `json:"runner_toolcache_status,omitempty"`
	RunnerUpdateBytes       *int64    `json:"runner_update_bytes,omitempty"`
	RunnerUpdateStatus      string    `json:"runner_update_status,omitempty"`
	RunnerDiagBytes         *int64    `json:"runner_diag_bytes,omitempty"`
	RunnerDiagStatus        string    `json:"runner_diag_status,omitempty"`
	DockerTotalBytes        *int64    `json:"docker_total_bytes,omitempty"`
	DockerTotalStatus       string    `json:"docker_total_status,omitempty"`
	DockerReclaimableBytes  *int64    `json:"docker_reclaimable_bytes,omitempty"`
	DockerReclaimableStatus string    `json:"docker_reclaimable_status,omitempty"`
	JournalBytes            *int64    `json:"journal_bytes,omitempty"`
	JournalStatus           string    `json:"journal_status,omitempty"`
	CleanupReclaimedBytes   int64     `json:"cleanup_reclaimed_bytes,omitempty"`
	CleanupLevel            string    `json:"cleanup_level"`
	CleanupAttempted        bool      `json:"cleanup_attempted"`
	CleanupSucceeded        bool      `json:"cleanup_succeeded"`
	CleanupStatus           string    `json:"cleanup_status"`
	FreeBytesBeforeCleanup  int64     `json:"free_bytes_before_cleanup"`
	FreeBytesAfterCleanup   int64     `json:"free_bytes_after_cleanup"`
	ObservedAt              time.Time `json:"observed_at"`
}

func (h runnerHealth) valid(now time.Time) bool {
	v2 := h.SchemaVersion != nil
	if v2 {
		if *h.SchemaVersion != 2 || !oneOf(h.HostMode, "dedicated", "shared") || h.RegisteredRunnerCount < 1 || h.RegisteredRunnerCount > 64 || h.CleanupReclaimedBytes < 0 || h.CleanupReclaimedBytes > 1<<60 {
			return false
		}
		for _, item := range []struct {
			value  *int64
			status string
		}{
			{h.RunnerToolcacheBytes, h.RunnerToolcacheStatus}, {h.RunnerUpdateBytes, h.RunnerUpdateStatus},
			{h.RunnerDiagBytes, h.RunnerDiagStatus}, {h.DockerTotalBytes, h.DockerTotalStatus},
			{h.DockerReclaimableBytes, h.DockerReclaimableStatus}, {h.JournalBytes, h.JournalStatus},
		} {
			if !validRunnerMeasurement(item.value, item.status) {
				return false
			}
		}
	} else if h.HostMode != "" || h.RegisteredRunnerCount != 0 {
		return false
	}
	if !runnerNamePattern.MatchString(h.RunnerName) || strings.TrimSpace(h.RunnerName) != h.RunnerName ||
		!runnerHostnamePattern.MatchString(h.Hostname) || !runnerFilesystemPattern.MatchString(h.Filesystem) {
		return false
	}
	// Bound storage to 1 EiB, well beyond runner disks and below JSON's overflow
	// hazards. df available bytes may exclude reserved filesystem blocks.
	if h.TotalBytes <= 0 || h.TotalBytes > 1<<60 || h.UsedBytes < 0 || h.FreeBytes < 0 ||
		h.UsedBytes > h.TotalBytes || h.FreeBytes > h.TotalBytes-h.UsedBytes ||
		h.FreeBytesBeforeCleanup < 0 || h.FreeBytesBeforeCleanup > h.TotalBytes ||
		h.FreeBytesAfterCleanup != h.FreeBytes || h.UsedPercent < 0 || h.UsedPercent > 100 {
		return false
	}
	if !validRunnerMeasurement(h.RunnerWorkBytes, h.RunnerWorkStatus) {
		return false
	}
	if h.CleanupAttempted {
		levels := []string{"aged", "aggressive"}
		if v2 {
			levels = []string{"routine", "pressure", "critical"}
		}
		if !oneOf(h.CleanupLevel, levels...) ||
			(h.CleanupSucceeded && h.CleanupStatus != "succeeded") ||
			(!h.CleanupSucceeded && h.CleanupStatus != "failed") {
			return false
		}
	} else if h.CleanupLevel != "none" || h.CleanupSucceeded || h.CleanupReclaimedBytes != 0 ||
		!oneOf(h.CleanupStatus, "not_needed", "job_active", "guard_unavailable") {
		return false
	}
	return !h.ObservedAt.Before(now.Add(-30*time.Minute)) && !h.ObservedAt.After(now.Add(2*time.Minute))
}

func validRunnerMeasurement(value *int64, status string) bool {
	if status == "unavailable" {
		return value == nil
	}
	return status == "measured" && value != nil && *value >= 0 && *value <= 1<<60
}

// HandleRunnerHealth is deliberately independent of user/device authentication.
// An absent or weak server key disables ingestion without disabling local cleanup.
func HandleRunnerHealth(w http.ResponseWriter, r *http.Request) {
	key := os.Getenv("RUNNER_HEALTH_AUTH_KEY")
	if len(key) < 32 || len(key) > 256 {
		http.Error(w, "runner health unavailable", http.StatusServiceUnavailable)
		return
	}
	expected := sha256.Sum256([]byte("Bearer " + key))
	provided := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	if subtle.ConstantTimeCompare(expected[:], provided[:]) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	decoder := json.NewDecoder(r.Body)
	// Decode fields individually to reject duplicates, null/missing required
	// values and unknown fields as well as ordinary malformed JSON.
	var h runnerHealth
	fields := map[string]json.RawMessage{}
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		runnerHealthBadRequest(w, err)
		return
	}
	for decoder.More() {
		name, e := decoder.Token()
		if e != nil {
			runnerHealthBadRequest(w, e)
			return
		}
		field, ok := name.(string)
		if !ok || fields[field] != nil || !oneOf(field,
			"runner_name", "hostname", "filesystem", "total_bytes", "used_bytes", "free_bytes", "used_percent",
			"runner_work_bytes", "runner_work_status", "cleanup_level", "cleanup_attempted", "cleanup_succeeded",
			"cleanup_status", "free_bytes_before_cleanup", "free_bytes_after_cleanup", "observed_at",
			"schema_version", "host_mode", "registered_runner_count", "runner_toolcache_bytes", "runner_toolcache_status",
			"runner_update_bytes", "runner_update_status", "runner_diag_bytes", "runner_diag_status",
			"docker_total_bytes", "docker_total_status", "docker_reclaimable_bytes", "docker_reclaimable_status",
			"journal_bytes", "journal_status", "cleanup_reclaimed_bytes") {
			runnerHealthBadRequest(w, nil)
			return
		}
		var value json.RawMessage
		if e = decoder.Decode(&value); e != nil {
			runnerHealthBadRequest(w, e)
			return
		}
		if string(value) == "null" && !oneOf(field, "runner_work_bytes", "runner_toolcache_bytes", "runner_update_bytes", "runner_diag_bytes", "docker_total_bytes", "docker_reclaimable_bytes", "journal_bytes") {
			runnerHealthBadRequest(w, nil)
			return
		}
		fields[field] = value
	}
	if _, err = decoder.Token(); err != nil {
		runnerHealthBadRequest(w, err)
		return
	}
	var extra any
	if err = decoder.Decode(&extra); err != io.EOF {
		runnerHealthBadRequest(w, err)
		return
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		runnerHealthBadRequest(w, err)
		return
	}
	strict := json.NewDecoder(strings.NewReader(string(raw)))
	strict.DisallowUnknownFields()
	required := []string{"runner_name", "hostname", "filesystem", "total_bytes", "used_bytes", "free_bytes",
		"used_percent", "runner_work_bytes", "runner_work_status", "cleanup_level", "cleanup_attempted",
		"cleanup_succeeded", "cleanup_status", "free_bytes_before_cleanup", "free_bytes_after_cleanup", "observed_at"}
	if fields["schema_version"] != nil {
		required = append(required, "schema_version", "host_mode", "registered_runner_count",
			"runner_toolcache_bytes", "runner_toolcache_status", "runner_update_bytes", "runner_update_status",
			"runner_diag_bytes", "runner_diag_status", "docker_total_bytes", "docker_total_status",
			"docker_reclaimable_bytes", "docker_reclaimable_status", "journal_bytes", "journal_status",
			"cleanup_reclaimed_bytes")
	}
	complete := len(fields) == len(required)
	for _, field := range required {
		complete = complete && fields[field] != nil
	}
	if err = strict.Decode(&h); err != nil || !complete || !h.valid(time.Now()) {
		runnerHealthBadRequest(w, err)
		return
	}
	if err = observeRunnerHealth(r.Context(), h); err != nil {
		http.Error(w, "runner health unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func runnerHealthBadRequest(w http.ResponseWriter, err error) {
	var oversized *http.MaxBytesError
	if errors.As(err, &oversized) {
		http.Error(w, "observation too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, "invalid runner health observation", http.StatusBadRequest)
}

func observeRunnerHealth(ctx context.Context, h runnerHealth) error {
	// PostgreSQL timestamps have microsecond precision. Normalize before comparing
	// the watermark so retrying a nanosecond timestamp is still a no-op.
	h.ObservedAt = h.ObservedAt.UTC().Truncate(time.Microsecond)
	return incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		key := runnerDiskPressure + ":" + h.RunnerName
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7242))`, key); err != nil {
			return err
		}
		// A current-state source receipt also retains healthy/watch watermarks.
		// This prevents a delayed high reading from reopening a resolved incident.
		source := "runner-health:" + h.RunnerName
		var last time.Time
		err := tx.QueryRow(ctx, `SELECT observed_at FROM incident_observation_receipts WHERE source_key=$1`, source).Scan(&last)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && !h.ObservedAt.After(last) {
			return nil
		}
		// Match detector lock ordering: expectation row before incident rows.
		_, err = tx.Exec(ctx, `INSERT INTO runner_health_expectations(host_name,expected_since,last_received_at,expected)
 VALUES($1,$2,$2,false) ON CONFLICT(host_name) DO UPDATE SET last_received_at=excluded.last_received_at`, h.RunnerName, time.Now().UTC())
		if err != nil {
			return err
		}
		var active bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incidents WHERE dedup_key=$1 AND resolved_at IS NULL)`, key).Scan(&active); err != nil {
			return err
		}
		raw, err := json.Marshal(h)
		if err != nil {
			return err
		}
		var details map[string]any
		if err = json.Unmarshal(raw, &details); err != nil {
			return err
		}
		healthy, warning, critical := runnerDiskPolicy(h)
		id, err := ObserveIncident(ctx, IncidentObservation{
			Type: runnerDiskPressure, Key: h.RunnerName, At: h.ObservedAt,
			Healthy:  healthy || (!active && !warning),
			Impacted: critical, Details: details,
		})
		if err != nil {
			return err
		}
		var receiptID *uuid.UUID
		if id != uuid.Nil {
			receiptID = &id
		}
		_, err = tx.Exec(ctx, `INSERT INTO incident_observation_receipts(source_key,incident_id,observed_at) VALUES($1,$2,$3)
 ON CONFLICT(source_key) DO UPDATE SET incident_id=excluded.incident_id,observed_at=excluded.observed_at`, source, receiptID, h.ObservedAt)
		if err != nil {
			return err
		}
		_, err = ObserveIncident(ctx, IncidentObservation{Type: runnerMaintenanceMissing, Key: h.RunnerName,
			At: time.Now().UTC(), Healthy: true, Details: map[string]any{"host_name": h.RunnerName}})
		return err
	})
}

func runnerDiskPolicy(h runnerHealth) (healthy, warning, critical bool) {
	if h.SchemaVersion == nil {
		return h.UsedPercent < 75, h.UsedPercent >= 80, h.UsedPercent >= 90
	}
	routine, pressure, emergency := int64(12), int64(8), int64(5)
	if h.HostMode == "shared" {
		routine, pressure, emergency = 15, 10, 7
	}
	gib := int64(1 << 30)
	healthy = h.UsedPercent < 70 && h.FreeBytes >= routine*gib
	warning = h.UsedPercent >= 80 || h.FreeBytes < pressure*gib
	critical = h.UsedPercent >= 90 || h.FreeBytes < emergency*gib
	return
}
