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
	RunnerName             string    `json:"runner_name"`
	Hostname               string    `json:"hostname"`
	Filesystem             string    `json:"filesystem"`
	TotalBytes             int64     `json:"total_bytes"`
	UsedBytes              int64     `json:"used_bytes"`
	FreeBytes              int64     `json:"free_bytes"`
	UsedPercent            int       `json:"used_percent"`
	RunnerWorkBytes        *int64    `json:"runner_work_bytes"`
	RunnerWorkStatus       string    `json:"runner_work_status"`
	CleanupLevel           string    `json:"cleanup_level"`
	CleanupAttempted       bool      `json:"cleanup_attempted"`
	CleanupSucceeded       bool      `json:"cleanup_succeeded"`
	CleanupStatus          string    `json:"cleanup_status"`
	FreeBytesBeforeCleanup int64     `json:"free_bytes_before_cleanup"`
	FreeBytesAfterCleanup  int64     `json:"free_bytes_after_cleanup"`
	ObservedAt             time.Time `json:"observed_at"`
}

func (h runnerHealth) valid(now time.Time) bool {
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
	if h.RunnerWorkStatus == "measured" {
		if h.RunnerWorkBytes == nil || *h.RunnerWorkBytes < 0 || *h.RunnerWorkBytes > 1<<60 {
			return false
		}
	} else if h.RunnerWorkStatus != "unavailable" || h.RunnerWorkBytes != nil {
		return false
	}
	if h.CleanupAttempted {
		if !oneOf(h.CleanupLevel, "aged", "aggressive") ||
			(h.CleanupSucceeded && h.CleanupStatus != "succeeded") ||
			(!h.CleanupSucceeded && h.CleanupStatus != "failed") {
			return false
		}
	} else if h.CleanupLevel != "none" || h.CleanupSucceeded ||
		!oneOf(h.CleanupStatus, "not_needed", "job_active", "guard_unavailable") {
		return false
	}
	return !h.ObservedAt.Before(now.Add(-30*time.Minute)) && !h.ObservedAt.After(now.Add(2*time.Minute))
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
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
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
			"cleanup_status", "free_bytes_before_cleanup", "free_bytes_after_cleanup", "observed_at") {
			runnerHealthBadRequest(w, nil)
			return
		}
		var value json.RawMessage
		if e = decoder.Decode(&value); e != nil {
			runnerHealthBadRequest(w, e)
			return
		}
		if string(value) == "null" && field != "runner_work_bytes" {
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
	if err = strict.Decode(&h); err != nil || len(fields) != 16 || !h.valid(time.Now()) {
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
		id, err := ObserveIncident(ctx, IncidentObservation{
			Type: runnerDiskPressure, Key: h.RunnerName, At: h.ObservedAt,
			Healthy:  h.UsedPercent < 75 || (!active && h.UsedPercent < 80),
			Impacted: h.UsedPercent >= 90, Details: details,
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
		return err
	})
}
