package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// ── App history ──────────────────────────────────────────────────────────────
//
// Install and removal events are derived by comparing each full app snapshot
// with the previous one for the same device. iOS feeds full
// InstalledApplicationList results (teacher refreshes and the daily history
// refresh); Android reports its launchable apps. The first snapshot is only a
// baseline: recording it as installs would flood the history on enrollment.

const (
	appHistoryRetention  = 90 * 24 * time.Hour
	appHistoryMaxApps    = 2000
	appHistoryMaxIDLen   = 255
	appHistoryMaxNameLen = 256
	appHistoryPageLimit  = 200
	// Android install times come from the device clock; allow modest skew
	// before discarding one as implausible.
	appHistoryClockSkew = 10 * time.Minute
)

type appSnapshotEntry struct {
	ID   string
	Name string
	// InstalledAt is the platform-reported install time, when it has one.
	InstalledAt *time.Time
}

type appHistoryEvent struct {
	AppID      string
	Name       string
	Event      string
	OccurredAt *time.Time
}

// diffAppSnapshots returns installs (present now, absent before) and removals
// (present before, absent now), sorted by app id for stable output. previous
// maps app id to the last known name.
func diffAppSnapshots(previous map[string]string, current []appSnapshotEntry, windowStart, detectedAt time.Time) []appHistoryEvent {
	events := []appHistoryEvent{}
	seen := make(map[string]struct{}, len(current))
	for _, app := range current {
		seen[app.ID] = struct{}{}
		if _, ok := previous[app.ID]; ok {
			continue
		}
		events = append(events, appHistoryEvent{AppID: app.ID, Name: app.Name, Event: "installed", OccurredAt: plausibleInstallTime(app.InstalledAt, windowStart, detectedAt)})
	}
	for id, name := range previous {
		if _, ok := seen[id]; !ok {
			events = append(events, appHistoryEvent{AppID: id, Name: name, Event: "removed"})
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].AppID != events[j].AppID {
			return events[i].AppID < events[j].AppID
		}
		return events[i].Event < events[j].Event
	})
	return events
}

// plausibleInstallTime keeps a reported install time only when it falls in the
// window in which the app appeared. An older time means the app was already
// installed but hidden from the snapshot (for example a disabled launcher
// entry), so claiming it as the install time would be misleading.
func plausibleInstallTime(reported *time.Time, windowStart, detectedAt time.Time) *time.Time {
	if reported == nil {
		return nil
	}
	at := reported.UTC()
	if at.Before(windowStart.Add(-appHistoryClockSkew)) || at.After(detectedAt.Add(appHistoryClockSkew)) {
		return nil
	}
	return &at
}

// normalizeAppSnapshot drops entries without an id, de-duplicates ids and
// bounds stored text. A missing name falls back to the id.
func normalizeAppSnapshot(apps []appSnapshotEntry) []appSnapshotEntry {
	out := make([]appSnapshotEntry, 0, len(apps))
	seen := make(map[string]struct{}, len(apps))
	for _, app := range apps {
		if app.ID == "" || len(app.ID) > appHistoryMaxIDLen || !utf8.ValidString(app.ID) {
			continue
		}
		if _, ok := seen[app.ID]; ok {
			continue
		}
		seen[app.ID] = struct{}{}
		name := app.Name
		if name == "" || !utf8.ValidString(name) {
			name = app.ID
		}
		if utf8.RuneCountInString(name) > appHistoryMaxNameLen {
			name = string([]rune(name)[:appHistoryMaxNameLen])
		}
		app.Name = name
		out = append(out, app)
	}
	return out
}

// recordAppSnapshot compares a full snapshot with the stored one, appends
// history events and stores the new snapshot. It runs inside the caller's
// transaction. Snapshots older than the stored one are ignored so a delayed
// result cannot rewind history.
func recordAppSnapshot(ctx context.Context, exec sqlExecutor, deviceID uuid.UUID, apps []appSnapshotEntry, capturedAt time.Time) error {
	capturedAt = capturedAt.UTC()
	apps = normalizeAppSnapshot(apps)
	if _, err := exec.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('app_history:'||$1::text, 0))`, deviceID); err != nil {
		return fmt.Errorf("lock app history: %w", err)
	}
	var previousAt *time.Time
	err := exec.QueryRow(ctx, `SELECT captured_at FROM device_app_snapshot_state WHERE device_id=$1`, deviceID).Scan(&previousAt)
	if err != nil && !isNoRows(err) {
		return fmt.Errorf("read app snapshot state: %w", err)
	}
	if previousAt != nil && !capturedAt.After(*previousAt) {
		return nil
	}
	if previousAt != nil {
		previous := map[string]string{}
		rows, err := exec.Query(ctx, `SELECT app_id, name FROM device_app_snapshots WHERE device_id=$1`, deviceID)
		if err != nil {
			return fmt.Errorf("read app snapshot: %w", err)
		}
		for rows.Next() {
			var id, name string
			if err = rows.Scan(&id, &name); err != nil {
				rows.Close()
				return fmt.Errorf("read app snapshot: %w", err)
			}
			previous[id] = name
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("read app snapshot: %w", err)
		}
		for _, event := range diffAppSnapshots(previous, apps, *previousAt, capturedAt) {
			if _, err = exec.Exec(ctx,
				`INSERT INTO device_app_events (device_id, app_id, name, event, occurred_at, detected_at, window_start)
				 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				deviceID, event.AppID, event.Name, event.Event, event.OccurredAt, capturedAt, *previousAt,
			); err != nil {
				return fmt.Errorf("record app history event: %w", err)
			}
		}
	}
	ids := make([]string, len(apps))
	names := make([]string, len(apps))
	for i, app := range apps {
		ids[i], names[i] = app.ID, app.Name
	}
	if _, err = exec.Exec(ctx, `DELETE FROM device_app_snapshots WHERE device_id=$1 AND NOT (app_id = ANY($2::text[]))`, deviceID, ids); err != nil {
		return fmt.Errorf("store app snapshot: %w", err)
	}
	if _, err = exec.Exec(ctx,
		`INSERT INTO device_app_snapshots (device_id, app_id, name)
		 SELECT $1, id, name FROM unnest($2::text[], $3::text[]) AS s(id, name)
		 ON CONFLICT (device_id, app_id) DO UPDATE SET name = EXCLUDED.name`,
		deviceID, ids, names,
	); err != nil {
		return fmt.Errorf("store app snapshot: %w", err)
	}
	if _, err = exec.Exec(ctx,
		`INSERT INTO device_app_snapshot_state (device_id, captured_at) VALUES ($1, $2)
		 ON CONFLICT (device_id) DO UPDATE SET captured_at = EXCLUDED.captured_at`,
		deviceID, capturedAt,
	); err != nil {
		return fmt.Errorf("store app snapshot state: %w", err)
	}
	return nil
}

// ── iOS daily history refresh ────────────────────────────────────────────────

// CommandPurposeAppHistory marks the background InstalledApplicationList that
// feeds only app history. It deliberately leaves the teacher-requested
// inventory (and its operation receipts) untouched.
const CommandPurposeAppHistory = "ios:AppHistory"

// refreshIOSAppHistory asks each managed iOS device for its full app list
// about once a day. Any full list in the window, teacher-requested or
// periodic, counts, and a per-device jitter spreads the fleet across the hour.
func refreshIOSAppHistory(ctx context.Context) error {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT d.id, d.udid FROM devices d JOIN users u ON u.id=d.student_id
 WHERE d.platform='ios' AND d.removed_at IS NULL AND d.management_ready_at IS NOT NULL AND u.is_active
 AND NOT EXISTS(SELECT 1 FROM mdm_commands c WHERE c.device_id=d.id AND c.request_type='InstalledApplicationList' AND c.purpose IN ('ios:InstalledAppList','ios:AppHistory')
  AND (c.state IN ('queued','pending','not_now') OR c.created_at>now()-make_interval(secs=>82800+mod(abs(hashtextextended(d.id::text,23)),3600)::int)))
 ORDER BY (SELECT max(created_at) FROM mdm_commands c WHERE c.device_id=d.id AND c.purpose IN ('ios:InstalledAppList','ios:AppHistory')) NULLS FIRST,d.id LIMIT 50`)
	if err != nil {
		return err
	}
	type device struct {
		id         uuid.UUID
		enrollment string
	}
	var devices []device
	for rows.Next() {
		var d device
		if err = rows.Scan(&d.id, &d.enrollment); err != nil {
			rows.Close()
			return err
		}
		devices = append(devices, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, d := range devices {
		// A failed enqueue is recorded as a failed command, which holds this
		// device's slot until the next window instead of retrying every pass.
		if _, err = enqueueCommand(ctx, d.id, d.enrollment, InstalledApplicationListCommandPlist(), CommandPurposeAppHistory, ""); err != nil && !errors.Is(err, errCommandDuplicatePending) {
			slog.Warn("app history refresh not queued", "device_id", d.id, "err", err)
		}
	}
	return nil
}

// StartAppHistoryRefresh runs the daily iOS app-list refresh on a short tick;
// the command ledger is the durable schedule.
func StartAppHistoryRefresh(ctx context.Context) {
	SafeGo(func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
				if err := refreshIOSAppHistory(attempt); err != nil {
					slog.Warn("app history refresh failed", "err", err)
				}
				cancel()
			}
		}
	})
}

// acceptAppHistorySnapshot records a periodic full app list in app history.
func acceptAppHistorySnapshot(ctx context.Context, deviceID uuid.UUID, apps []reportedApp) error {
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		return recordAppSnapshot(ctx, exec, deviceID, iosAppSnapshot(apps), time.Now().UTC())
	})
}

func iosAppSnapshot(apps []reportedApp) []appSnapshotEntry {
	entries := make([]appSnapshotEntry, 0, len(apps))
	for _, app := range apps {
		entries = append(entries, appSnapshotEntry{ID: app.Identifier, Name: app.Name})
	}
	return entries
}

// CleanupAppHistory removes events older than the retention window in small
// batches, mirroring the other hourly retention passes.
func CleanupAppHistory(ctx context.Context, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		result, err := dbForContext(ctx).Exec(ctx, `DELETE FROM device_app_events WHERE id IN (SELECT id FROM device_app_events WHERE detected_at<$1 ORDER BY detected_at,id LIMIT 10000)`, now.UTC().Add(-appHistoryRetention))
		if err != nil {
			return err
		}
		if result.RowsAffected() < 10000 {
			return nil
		}
	}
}

type appHistoryRow struct {
	ID          int64      `json:"id"`
	AppID       string     `json:"app_id"`
	Name        string     `json:"name"`
	Event       string     `json:"event"`
	OccurredAt  *time.Time `json:"occurred_at"`
	DetectedAt  time.Time  `json:"detected_at"`
	WindowStart *time.Time `json:"window_start"`
}

// HandleTeacherAppHistory returns an owned device's install and removal
// events, newest first. `before` is the id cursor from the previous page.
func HandleTeacherAppHistory(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, ok := deviceIDParam(w, r)
	if !ok {
		return
	}
	if !requireOwnedDevice(w, r, deviceID, t) {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > appHistoryPageLimit {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	var before *int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 1 {
			http.Error(w, "invalid cursor", http.StatusBadRequest)
			return
		}
		before = &parsed
	}
	ctx := r.Context()
	rows, err := dbForContext(ctx).Query(ctx,
		`SELECT id, app_id, name, event, occurred_at, detected_at, window_start
		 FROM device_app_events
		 WHERE device_id=$1 AND detected_at>=$2 AND ($3::bigint IS NULL OR id<$3)
		 ORDER BY id DESC LIMIT $4`,
		deviceID, time.Now().UTC().Add(-appHistoryRetention), before, limit+1,
	)
	if err != nil {
		http.Error(w, "app history unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	events := make([]appHistoryRow, 0, limit+1)
	for rows.Next() {
		var e appHistoryRow
		if err := rows.Scan(&e.ID, &e.AppID, &e.Name, &e.Event, &e.OccurredAt, &e.DetectedAt, &e.WindowStart); err != nil {
			http.Error(w, "app history unavailable", http.StatusServiceUnavailable)
			return
		}
		events = append(events, e)
	}
	if rows.Err() != nil {
		http.Error(w, "app history unavailable", http.StatusServiceUnavailable)
		return
	}
	rows.Close()
	var next *string
	if len(events) > limit {
		events = events[:limit]
		cursor := strconv.FormatInt(events[len(events)-1].ID, 10)
		next = &cursor
	}
	// The latest snapshot time tells the dashboard how fresh the history is
	// and whether a baseline exists at all.
	var lastSnapshotAt *time.Time
	err = dbForContext(ctx).QueryRow(ctx, `SELECT captured_at FROM device_app_snapshot_state WHERE device_id=$1`, deviceID).Scan(&lastSnapshotAt)
	if err != nil && !isNoRows(err) {
		http.Error(w, "app history unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSONMeta(w, http.StatusOK, events, map[string]any{"next_before": next, "last_snapshot_at": lastSnapshotAt})
}

// ── Android snapshot upload ──────────────────────────────────────────────────

type androidAppSnapshotRequest struct {
	Apps []struct {
		PackageName string `json:"package_name"`
		Label       string `json:"label"`
		// Device-clock epoch milliseconds from PackageInfo.firstInstallTime.
		FirstInstallTimeMs *int64 `json:"first_install_time_ms"`
	} `json:"apps"`
}

const appSnapshotBodyLimit = 512 << 10

// HandleAppSnapshotCheckin accepts an Android device's full list of
// launchable apps and records install and removal events against the
// previous list. The server receipt time orders snapshots because the device
// clock is not trusted.
func HandleAppSnapshotCheckin(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, appSnapshotBodyLimit)
	deviceID, ok := deviceIDFromCheckin(w, r)
	if !ok {
		return
	}
	var body androidAppSnapshotRequest
	if err := decodeStrictJSON(r, &body); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid request body", http.StatusBadRequest)
		}
		return
	}
	if len(body.Apps) > appHistoryMaxApps {
		http.Error(w, "too many apps", http.StatusBadRequest)
		return
	}
	entries := make([]appSnapshotEntry, 0, len(body.Apps))
	for _, app := range body.Apps {
		if !validScreenTimeString(app.PackageName, appHistoryMaxIDLen) {
			http.Error(w, "invalid app entry", http.StatusBadRequest)
			return
		}
		entry := appSnapshotEntry{ID: app.PackageName}
		// A malformed label is not worth losing the snapshot over; the
		// package name stands in for it.
		if validScreenTimeString(app.Label, 1024) {
			entry.Name = app.Label
		}
		if app.FirstInstallTimeMs != nil && *app.FirstInstallTimeMs > 0 {
			at := time.UnixMilli(*app.FirstInstallTimeMs).UTC()
			entry.InstalledAt = &at
		}
		entries = append(entries, entry)
	}
	ctx := r.Context()
	var platform string
	var removed *time.Time
	if err := dbForContext(ctx).QueryRow(ctx, `SELECT platform, removed_at FROM devices WHERE id=$1`, deviceID).Scan(&platform, &removed); err != nil {
		if isNoRows(err) {
			http.Error(w, "device not found", http.StatusNotFound)
			return
		}
		http.Error(w, "app snapshot unavailable", http.StatusServiceUnavailable)
		return
	}
	if removed != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if platform != "android" {
		http.Error(w, "not an Android device", http.StatusBadRequest)
		return
	}
	if err := withDBTransaction(ctx, func(exec sqlExecutor) error {
		return recordAppSnapshot(ctx, exec, deviceID, entries, time.Now().UTC())
	}); err != nil {
		http.Error(w, "app snapshot unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
