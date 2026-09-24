package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
	_ "time/tzdata" // Embed IANA zones in the minimal Core runtime image.

	"core/internal/db"
	"core/internal/security"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	screenTimeRequestTTL       = 10 * time.Minute
	screenTimeRetention        = 24 * time.Hour
	screenTimeHistoryRetention = 31 * 24 * time.Hour
	screenTimeBodyLimit        = 256 * 1024
	screenTimeMaxEntries       = 200
	screenTimeFutureSkew       = 5 * time.Minute
)

var (
	errScreenTimeNotFound  = errors.New("screen-time request not found")
	errScreenTimeForbidden = errors.New("screen-time request belongs to another device")
	errScreenTimeExpired   = errors.New("screen-time request expired")
)

const screenTimeRequestSelectColumns = `id, device_id, requested_by, status, requested_at, expires_at,
        range_start, range_end,
        completed_at, failure_code, captured_at, device_timezone, total_foreground_ms`

type screenTimeRequestResponse struct {
	ID                string     `json:"id"`
	DeviceID          string     `json:"device_id"`
	RequestedBy       string     `json:"requested_by"`
	Status            string     `json:"status"`
	RequestedAt       time.Time  `json:"requested_at"`
	ExpiresAt         time.Time  `json:"expires_at"`
	RangeStart        time.Time  `json:"range_start"`
	RangeEnd          time.Time  `json:"range_end"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
	FailureCode       *string    `json:"failure_code,omitempty"`
	CapturedAt        *time.Time `json:"captured_at,omitempty"`
	DeviceTimezone    *string    `json:"device_timezone,omitempty"`
	TotalForegroundMS *int64     `json:"total_foreground_ms,omitempty"`
}

type screenTimeEntryResponse struct {
	PackageName  string  `json:"package_name"`
	AppLabel     *string `json:"app_label,omitempty"`
	ForegroundMS int64   `json:"foreground_ms"`
	AppCategory  *int    `json:"app_category,omitempty"`
}

type screenTimeSnapshotResponse struct {
	DayStart          *time.Time                `json:"day_start,omitempty"`
	RequestID         string                    `json:"request_id"`
	CapturedAt        time.Time                 `json:"captured_at"`
	CompletedAt       time.Time                 `json:"completed_at"`
	DeviceTimezone    *string                   `json:"device_timezone,omitempty"`
	TotalForegroundMS int64                     `json:"total_foreground_ms"`
	Entries           []screenTimeEntryResponse `json:"entries"`
}

type screenTimeResultResponse struct {
	RequestID         string     `json:"request_id"`
	DeviceID          string     `json:"device_id"`
	Status            string     `json:"status"`
	FailureCode       *string    `json:"failure_code,omitempty"`
	CapturedAt        *time.Time `json:"captured_at,omitempty"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
	TotalForegroundMS *int64     `json:"total_foreground_ms,omitempty"`
}

type screenTimeReadResponse struct {
	PendingRequest *screenTimeRequestResponse  `json:"pending_request"`
	Snapshot       *screenTimeSnapshotResponse `json:"snapshot"`
	LatestResult   *screenTimeResultResponse   `json:"latest_result"`
}

type ScreenTimeHeartbeatRequest struct {
	ID         string    `json:"id"`
	RangeStart time.Time `json:"range_start"`
	RangeEnd   time.Time `json:"range_end"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type screenTimeCheckinEntry struct {
	PackageName  string  `json:"package_name"`
	AppLabel     *string `json:"app_label"`
	ForegroundMS int64   `json:"foreground_ms"`
	AppCategory  *int    `json:"app_category"`
}

type screenTimeCheckinRequest struct {
	Status         string                   `json:"status"`
	RequestID      uuid.UUID                `json:"request_id"`
	CapturedAt     time.Time                `json:"captured_at"`
	DeviceTimezone string                   `json:"device_timezone"`
	FailureCode    string                   `json:"failure_code"`
	Apps           []screenTimeCheckinEntry `json:"apps"`
}

type screenTimeRequestState struct {
	ID          uuid.UUID
	DeviceID    uuid.UUID
	RequestedBy uuid.UUID
	Status      string
	RequestedAt time.Time
	ExpiresAt   time.Time
	RangeStart  time.Time
	RangeEnd    time.Time
	CompletedAt *time.Time
	FailureCode *string
	CapturedAt  *time.Time
	Timezone    *string
	TotalMS     *int64
}

func (s screenTimeRequestState) response() screenTimeRequestResponse {
	return screenTimeRequestResponse{
		ID:                s.ID.String(),
		DeviceID:          s.DeviceID.String(),
		RequestedBy:       s.RequestedBy.String(),
		Status:            s.Status,
		RequestedAt:       s.RequestedAt,
		ExpiresAt:         s.ExpiresAt,
		RangeStart:        s.RangeStart,
		RangeEnd:          s.RangeEnd,
		CompletedAt:       s.CompletedAt,
		FailureCode:       s.FailureCode,
		CapturedAt:        s.CapturedAt,
		DeviceTimezone:    s.Timezone,
		TotalForegroundMS: s.TotalMS,
	}
}

func scanScreenTimeRequest(s scanner) (screenTimeRequestState, error) {
	var request screenTimeRequestState
	err := s.Scan(
		&request.ID,
		&request.DeviceID,
		&request.RequestedBy,
		&request.Status,
		&request.RequestedAt,
		&request.ExpiresAt,
		&request.RangeStart,
		&request.RangeEnd,
		&request.CompletedAt,
		&request.FailureCode,
		&request.CapturedAt,
		&request.Timezone,
		&request.TotalMS,
	)
	return request, err
}

func isNoRows(err error) bool {
	return err != nil && (errors.Is(err, pgx.ErrNoRows) || strings.Contains(strings.ToLower(err.Error()), "no rows"))
}

func HandleTeacherCreateScreenTimeRequest(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}
	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var platform string
	var pushToken *string
	if err := db.Pool.QueryRow(r.Context(),
		"SELECT platform, push_token FROM devices WHERE id = $1", deviceID,
	).Scan(&platform, &pushToken); err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}

	now := time.Now().UTC()
	expiresAt := now.Add(screenTimeRequestTTL)
	rangeStart, rangeEnd := schoolDayRange(now)
	var request screenTimeRequestState
	responseCode := http.StatusAccepted
	replayed := false
	operationID, err := acceptDeviceOperation(r, deviceID, "screen_time", struct{}{}, &responseCode, func(executor sqlExecutor) error {
		if _, err := executor.Exec(r.Context(),
			`UPDATE screen_time_requests
			 SET status = 'expired', failure_code = 'expired'
			 WHERE device_id = $1 AND status = 'pending' AND expires_at <= $2`,
			deviceID, now,
		); err != nil {
			return err
		}

		row := executor.QueryRow(r.Context(),
			`SELECT `+screenTimeRequestSelectColumns+`
			 FROM screen_time_requests
			 WHERE device_id = $1 AND status = 'pending' AND expires_at > $2
			 FOR UPDATE`,
			deviceID, now,
		)
		request, err = scanScreenTimeRequest(row)
		if err == nil {
			return nil
		}
		if !isNoRows(err) {
			return err
		}

		candidate := screenTimeRequestState{
			ID:          uuid.New(),
			DeviceID:    deviceID,
			RequestedBy: t.ID,
			Status:      "pending",
			RequestedAt: now,
			ExpiresAt:   expiresAt,
			RangeStart:  rangeStart,
			RangeEnd:    rangeEnd,
		}
		_, err = executor.Exec(r.Context(),
			`INSERT INTO screen_time_requests
			 (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
			 VALUES ($1, $2, $3, 'pending', $4, $5, $6, $7)
			 ON CONFLICT (device_id) WHERE status = 'pending' DO NOTHING`,
			candidate.ID, candidate.DeviceID, candidate.RequestedBy, candidate.RequestedAt, candidate.ExpiresAt,
			candidate.RangeStart, candidate.RangeEnd,
		)
		if err != nil {
			return err
		}
		request, err = scanScreenTimeRequest(executor.QueryRow(r.Context(),
			`SELECT `+screenTimeRequestSelectColumns+`
			 FROM screen_time_requests
			 WHERE device_id = $1 AND status = 'pending' AND expires_at > $2
			 FOR UPDATE`,
			deviceID, now,
		))
		return err
	}, func() uuid.UUID { return request.ID }, func(executor sqlExecutor, source uuid.UUID) error {
		replayed = true
		var err error
		request, err = scanScreenTimeRequest(executor.QueryRow(r.Context(), `SELECT `+screenTimeRequestSelectColumns+` FROM screen_time_requests WHERE id=$1 AND device_id=$2`, source, deviceID))
		return err
	})
	if err != nil {
		slog.Error("screen-time request persistence failed", "device_id", deviceID, "err", err)
		code := http.StatusServiceUnavailable
		if errors.Is(err, errOperationIntentConflict) {
			code = http.StatusConflict
		}
		if errors.Is(err, errOperationKeyInvalid) {
			code = http.StatusBadRequest
		}
		http.Error(w, "screen-time request unavailable", code)
		return
	}

	delivery := "pending_reconciliation"
	if !replayed && platform == "android" && pushToken != nil && *pushToken != "" && firebaseCommandReady() {
		commandCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		err := sendScreenTimeRequestCommand(commandCtx, *pushToken, request)
		cancel()
		if err == nil {
			delivery = "immediate"
		}
		if err != nil {
			slog.Warn("screen-time request delivery failed", "device_id", deviceID, "err", err)
		}
	}

	writeJSONMeta(w, http.StatusAccepted, map[string]any{
		"request":  request.response(),
		"delivery": delivery,
	}, operationMetadata(operationID))
}

var sendScreenTimeRequestCommand = func(ctx context.Context, token string, request screenTimeRequestState) error {
	// Content-free nudge: FCM is not authenticated, so the request payload is
	// never sent over push. The device checks in and applies the authoritative
	// screen-time request from the authenticated heartbeat response.
	return sendAndroidCommand(ctx, token, map[string]string{"action": "checkin"})
}

func HandleTeacherGetScreenTime(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}
	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	now := time.Now().UTC()
	if window := r.URL.Query().Get("window"); window != "" {
		start, err := screenTimeWindowStart(window, now)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		start, end, err := activityScreenRange(r, start, now)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Existing window reads stay inclusive. Explicit ranges end exclusively.
		if r.URL.Query().Get("until") != "" {
			end = end.Add(-time.Nanosecond)
		}
		snapshots, err := readScreenTimeHistory(r.Context(), deviceID, start, end)
		if err != nil {
			http.Error(w, "screen-time history unavailable", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"snapshots": snapshots})
		return
	}
	if _, err := db.Pool.Exec(r.Context(),
		`UPDATE screen_time_requests SET status = 'expired', failure_code = 'expired'
		 WHERE device_id = $1 AND status = 'pending' AND expires_at <= $2`, deviceID, now,
	); err != nil {
		http.Error(w, "screen-time read unavailable", http.StatusServiceUnavailable)
		return
	}

	response := screenTimeReadResponse{}
	requestRow := db.Pool.QueryRow(r.Context(),
		`SELECT `+screenTimeRequestSelectColumns+`
		 FROM screen_time_requests
		 WHERE device_id = $1 AND status = 'pending' AND expires_at > $2
		 ORDER BY requested_at DESC LIMIT 1`, deviceID, now,
	)
	request, scanErr := scanScreenTimeRequest(requestRow)
	if scanErr == nil {
		requestResponse := request.response()
		response.PendingRequest = &requestResponse
	} else if !isNoRows(scanErr) {
		http.Error(w, "screen-time read unavailable", http.StatusInternalServerError)
		return
	}

	var snapshot screenTimeSnapshotResponse
	var snapshotDeviceID uuid.UUID
	var snapshotCaptured time.Time
	var snapshotTimezone *string
	var snapshotTotal int64
	var snapshotRequestID uuid.UUID
	var snapshotCompleted time.Time
	snapshotErr := db.Pool.QueryRow(r.Context(),
		`SELECT id, device_id, captured_at, device_timezone, total_foreground_ms, completed_at
		 FROM screen_time_requests
		 WHERE device_id = $1 AND status = 'completed'
		   AND completed_at > $2 AND captured_at IS NOT NULL
		 ORDER BY completed_at DESC LIMIT 1`, deviceID, now.Add(-screenTimeRetention),
	).Scan(&snapshotRequestID, &snapshotDeviceID, &snapshotCaptured, &snapshotTimezone, &snapshotTotal, &snapshotCompleted)
	if snapshotErr == nil {
		if snapshotDeviceID != deviceID {
			http.Error(w, "screen-time read unavailable", http.StatusInternalServerError)
			return
		}
		var entries []screenTimeEntryResponse
		var err error
		if r.URL.Query().Get("summary") != "true" {
			entries, err = readScreenTimeEntries(r.Context(), snapshotRequestID)
		}
		if err != nil {
			http.Error(w, "screen-time read unavailable", http.StatusInternalServerError)
			return
		}
		snapshot = screenTimeSnapshotResponse{
			RequestID:         snapshotRequestID.String(),
			CapturedAt:        snapshotCaptured,
			CompletedAt:       snapshotCompleted,
			DeviceTimezone:    snapshotTimezone,
			TotalForegroundMS: snapshotTotal,
			Entries:           entries,
		}
		response.Snapshot = &snapshot
	} else if !isNoRows(snapshotErr) {
		http.Error(w, "screen-time read unavailable", http.StatusInternalServerError)
		return
	}

	var latestRequestID, latestDeviceID uuid.UUID
	var latestStatus string
	var latestFailureCode *string
	var latestCapturedAt, latestCompletedAt *time.Time
	var latestTotal *int64
	latestErr := db.Pool.QueryRow(r.Context(),
		`SELECT id, device_id, status, failure_code, captured_at, completed_at, total_foreground_ms
		 FROM screen_time_requests
		 WHERE device_id = $1
		   AND status IN ('completed', 'permission_denied', 'failed', 'expired')
		   AND COALESCE(completed_at, requested_at) > $2
		 ORDER BY COALESCE(completed_at, requested_at) DESC LIMIT 1`,
		deviceID, now.Add(-screenTimeRetention),
	).Scan(
		&latestRequestID, &latestDeviceID, &latestStatus, &latestFailureCode,
		&latestCapturedAt, &latestCompletedAt, &latestTotal,
	)
	if latestErr == nil {
		result := &screenTimeResultResponse{
			RequestID:         latestRequestID.String(),
			DeviceID:          latestDeviceID.String(),
			Status:            latestStatus,
			TotalForegroundMS: latestTotal,
		}
		result.FailureCode = latestFailureCode
		result.CapturedAt = latestCapturedAt
		result.CompletedAt = latestCompletedAt
		response.LatestResult = result
	} else if !isNoRows(latestErr) {
		http.Error(w, "screen-time read unavailable", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func readScreenTimeEntries(ctx context.Context, requestID uuid.UUID) ([]screenTimeEntryResponse, error) {
	rows, err := db.Pool.Query(ctx,
		`SELECT package_name, app_label, foreground_ms, app_category
		 FROM screen_time_entries WHERE request_id = $1
		 ORDER BY foreground_ms DESC, package_name ASC`, requestID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]screenTimeEntryResponse, 0)
	for rows.Next() {
		var entry screenTimeEntryResponse
		if err := rows.Scan(&entry.PackageName, &entry.AppLabel, &entry.ForegroundMS, &entry.AppCategory); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func deviceIDFromCheckin(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	rawHeader := r.Header.Get("X-Device-ID")
	if rawHeader == "" {
		http.Error(w, "missing X-Device-ID", http.StatusBadRequest)
		return uuid.Nil, false
	}
	deviceID, err := security.VerifyDeviceToken(rawHeader, jwtSecret(), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		http.Error(w, "invalid or unauthorized device token", http.StatusUnauthorized)
		return uuid.Nil, false
	}
	return deviceID, true
}

func HandleScreenTimeCheckin(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, screenTimeBodyLimit)
	deviceID, ok := deviceIDFromCheckin(w, r)
	if !ok {
		return
	}
	var body screenTimeCheckinRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&body); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "request body too large") {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid request body", http.StatusBadRequest)
		}
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if body.RequestID == uuid.Nil ||
		(body.Status != "completed" && body.Status != "permission_denied" && body.Status != "failed") {
		http.Error(w, "invalid screen-time status or request_id", http.StatusBadRequest)
		return
	}
	if body.Status == "failed" {
		// Generic failure is accepted only with a bounded, machine-readable
		// lower-case code so clients cannot persist arbitrary failure text.
		if !validScreenTimeFailureCode(body.FailureCode) {
			http.Error(w, "failed status requires a valid failure_code", http.StatusBadRequest)
			return
		}
	} else if body.FailureCode != "" {
		http.Error(w, "failure_code is only valid with failed status", http.StatusBadRequest)
		return
	}
	if body.DeviceTimezone != "" {
		if !validScreenTimeString(body.DeviceTimezone, 128) {
			http.Error(w, "invalid device_timezone", http.StatusBadRequest)
			return
		}
		if _, err := time.LoadLocation(body.DeviceTimezone); err != nil {
			http.Error(w, "invalid device_timezone", http.StatusBadRequest)
			return
		}
	}
	if body.Status == "completed" {
		if len(body.Apps) > screenTimeMaxEntries {
			http.Error(w, "too many app entries", http.StatusBadRequest)
			return
		}
		seen := make(map[string]struct{}, len(body.Apps))
		for _, app := range body.Apps {
			if !validScreenTimeAppCategory(app.AppCategory) {
				http.Error(w, "invalid app_category", http.StatusBadRequest)
				return
			}
			if !validScreenTimeString(app.PackageName, 256) || app.AppLabel != nil && !validScreenTimeString(*app.AppLabel, 256) {
				http.Error(w, "invalid app entry", http.StatusBadRequest)
				return
			}
			if _, exists := seen[app.PackageName]; exists {
				http.Error(w, "duplicate package_name", http.StatusBadRequest)
				return
			}
			seen[app.PackageName] = struct{}{}
		}
	} else if len(body.Apps) > 0 {
		http.Error(w, "apps are only valid with completed status", http.StatusBadRequest)
		return
	}

	now := time.Now().UTC()
	var request screenTimeRequestState
	idempotent := false
	expired := false
	expiredTransition := false
	err := withDBTransaction(r.Context(), func(executor sqlExecutor) error {
		var err error
		request, err = scanScreenTimeRequest(executor.QueryRow(r.Context(),
			`SELECT `+screenTimeRequestSelectColumns+`
			 FROM screen_time_requests WHERE id = $1 FOR UPDATE`, body.RequestID,
		))
		if err != nil {
			if isNoRows(err) {
				return errScreenTimeNotFound
			}
			return err
		}
		if request.DeviceID != deviceID {
			return errScreenTimeForbidden
		}
		if request.Status == "expired" {
			expired = true
			return nil
		}
		if request.Status != "pending" {
			idempotent = true
			return nil
		}
		if !now.Before(request.ExpiresAt) {
			failureCode := "expired"
			request.Status = "expired"
			request.CompletedAt = &now
			request.FailureCode = &failureCode
			if _, err := executor.Exec(r.Context(),
				`UPDATE screen_time_requests
				 SET status = 'expired', completed_at = $1, failure_code = 'expired'
				 WHERE id = $2 AND status = 'pending'`, now, request.ID,
			); err != nil {
				return err
			}
			expired = true
			expiredTransition = true
			return nil
		}

		capturedAt := body.CapturedAt
		if capturedAt.IsZero() {
			if body.Status == "completed" {
				capturedAt = request.RangeEnd
			} else {
				capturedAt = now
			}
		}
		if body.Status == "completed" {
			if err := validateScreenTimeCapturedAt(capturedAt, request, now); err != nil {
				return err
			}
		} else if capturedAt.After(now.Add(screenTimeFutureSkew)) {
			return fmt.Errorf("captured_at is unreasonably in the future")
		}

		if body.Status == "completed" {
			maxForegroundMS := request.RangeEnd.Sub(request.RangeStart).Milliseconds()
			for _, app := range body.Apps {
				if app.ForegroundMS <= 0 || app.ForegroundMS > maxForegroundMS {
					return fmt.Errorf("foreground_ms outside requested range")
				}
			}
		}
		if body.Status == "completed" {
			var total int64
			for _, app := range body.Apps {
				total += app.ForegroundMS
				if _, err := executor.Exec(r.Context(),
					`INSERT INTO screen_time_entries (request_id, package_name, app_label, foreground_ms, app_category)
					 VALUES ($1, $2, $3, $4, $5)`,
					request.ID, app.PackageName, app.AppLabel, app.ForegroundMS, app.AppCategory,
				); err != nil {
					return err
				}
			}
			request.TotalMS = &total
		} else {
			request.TotalMS = nil
		}
		request.Status = body.Status
		request.CompletedAt = &now
		request.CapturedAt = &capturedAt
		request.Timezone = nil
		if body.DeviceTimezone != "" {
			tz := body.DeviceTimezone
			request.Timezone = &tz
		}
		failureCode := ""
		if body.Status != "completed" {
			failureCode = body.Status
			if body.Status == "failed" {
				failureCode = body.FailureCode
			}
			request.FailureCode = &failureCode
		} else {
			request.FailureCode = nil
		}
		_, err = executor.Exec(r.Context(),
			`UPDATE screen_time_requests
			 SET status = $1, completed_at = $2, failure_code = $3,
			     captured_at = $4, device_timezone = $5, total_foreground_ms = $6
			 WHERE id = $7 AND status = 'pending'`,
			request.Status, request.CompletedAt, request.FailureCode,
			request.CapturedAt, request.Timezone, request.TotalMS, request.ID,
		)
		if err != nil {
			return err
		}
		if body.Status == "completed" {
			_, err = executor.Exec(r.Context(),
				`DELETE FROM screen_time_requests
				 WHERE device_id = $1 AND status = 'completed' AND id <> $2
                 AND range_start = $3`,
				deviceID, request.ID, request.RangeStart,
			)
		}
		return err
	})
	if err != nil {
		switch {
		case errors.Is(err, errScreenTimeNotFound):
			http.Error(w, "screen-time request not found", http.StatusNotFound)
		case errors.Is(err, errScreenTimeForbidden):
			http.Error(w, "forbidden", http.StatusForbidden)
		case errors.Is(err, errScreenTimeExpired):
			http.Error(w, "screen-time request expired", http.StatusConflict)
		case strings.Contains(err.Error(), "foreground_ms"),
			strings.Contains(err.Error(), "captured_at"):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, "screen-time completion unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	if expired {
		if expiredTransition {
			broadcastScreenTimeResult(r.Context(), request)
		}
		http.Error(w, "screen-time request expired", http.StatusConflict)
		return
	}
	if !idempotent {
		broadcastScreenTimeResult(r.Context(), request)
	}
	writeJSON(w, http.StatusOK, request.response())
}

func validScreenTimeString(value string, max int) bool {
	return value != "" && len(value) <= max && strings.TrimSpace(value) == value &&
		!strings.ContainsAny(value, "\x00\r\n")
}

func validScreenTimeAppCategory(category *int) bool {
	return category == nil || (*category >= 0 && *category <= 255)
}

func validateScreenTimeCapturedAt(
	capturedAt time.Time,
	request screenTimeRequestState,
	now time.Time,
) error {
	if capturedAt.Before(request.RangeStart) || capturedAt.After(request.RangeEnd) {
		return fmt.Errorf("captured_at outside requested range")
	}
	if capturedAt.After(now.Add(screenTimeFutureSkew)) {
		return fmt.Errorf("captured_at is unreasonably in the future")
	}
	return nil
}

func validScreenTimeFailureCode(value string) bool {
	if value == "" || len(value) > 64 || strings.TrimSpace(value) != value {
		return false
	}
	for _, char := range value {
		if (char < 'a' || char > 'z') &&
			(char < '0' || char > '9') && char != '.' && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func broadcastScreenTimeResult(ctx context.Context, request screenTimeRequestState) {
	var teacherID uuid.UUID
	if err := db.Pool.QueryRow(ctx,
		`SELECT u.created_by FROM devices d JOIN users u ON u.id = d.student_id WHERE d.id = $1`,
		request.DeviceID,
	).Scan(&teacherID); err != nil {
		return
	}
	var captured any
	if request.CapturedAt != nil {
		captured = request.CapturedAt.Format(time.RFC3339)
	}
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(map[string]any{
		"type": "screen_time_result",
		"data": screenTimeResultPayload(request, captured),
	}))
}

func screenTimeResultPayload(request screenTimeRequestState, captured any) map[string]any {
	return map[string]any{
		"device_id":           request.DeviceID.String(),
		"request_id":          request.ID.String(),
		"status":              request.Status,
		"captured_at":         captured,
		"completed_at":        request.CompletedAt,
		"failure_code":        request.FailureCode,
		"total_foreground_ms": request.TotalMS,
	}
}

func schoolLocation() *time.Location {
	timezone := strings.TrimSpace(os.Getenv("SCHOOL_TIMEZONE"))
	if timezone == "" {
		timezone = "Europe/Istanbul"
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		slog.Warn("invalid SCHOOL_TIMEZONE; using UTC", "timezone", timezone, "err", err)
		location = time.UTC
	}
	return location
}

func schoolDayRange(now time.Time) (time.Time, time.Time) {
	location := schoolLocation()
	localNow := now.In(location)
	start := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, location)
	return start.UTC(), now.UTC()
}

// CleanupScreenTime expires pending work and removes completed snapshots older
// than the retention window; the function is exported for monitor and tests.
func CleanupScreenTime(ctx context.Context, now time.Time) error {
	return withDBTransaction(ctx, func(executor sqlExecutor) error {
		if _, err := executor.Exec(ctx,
			`UPDATE screen_time_requests SET status = 'expired', failure_code = 'expired'
			 WHERE status = 'pending' AND expires_at <= $1`, now.UTC(),
		); err != nil {
			return err
		}
		_, err := executor.Exec(ctx,
			`DELETE FROM screen_time_requests
			 WHERE status IN ('completed', 'permission_denied', 'failed', 'expired')
			   AND COALESCE(completed_at, expires_at) < CASE WHEN status = 'completed' THEN $2::timestamptz ELSE $1::timestamptz END`,
			now.UTC().Add(-screenTimeRetention), now.UTC().Add(-screenTimeHistoryRetention),
		)
		return err
	})
}

func PendingScreenTimeRequest(ctx context.Context, deviceID uuid.UUID, now time.Time) (*ScreenTimeHeartbeatRequest, error) {
	if _, err := db.Pool.Exec(ctx,
		`UPDATE screen_time_requests SET status = 'expired', failure_code = 'expired'
		 WHERE device_id = $1 AND status = 'pending' AND expires_at <= $2`, deviceID, now.UTC(),
	); err != nil {
		return nil, err
	}
	request, err := scanScreenTimeRequest(db.Pool.QueryRow(ctx,
		`SELECT `+screenTimeRequestSelectColumns+`
		 FROM screen_time_requests
		 WHERE device_id = $1 AND status = 'pending' AND expires_at > $2
		 ORDER BY requested_at DESC LIMIT 1`, deviceID, now.UTC(),
	))
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ScreenTimeHeartbeatRequest{
		ID:         request.ID.String(),
		RangeStart: request.RangeStart,
		RangeEnd:   request.RangeEnd,
		ExpiresAt:  request.ExpiresAt,
	}, nil
}

// Retained reports represent observed days, not continuous device collection.
func screenTimeWindowStart(window string, now time.Time) (time.Time, error) {
	days := 1
	switch window {
	case "today":
	case "7d":
		days = 7
	case "30d":
		days = 30
	default:
		return time.Time{}, errors.New("invalid screen-time window")
	}
	local := now.In(schoolLocation())
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
	return start.AddDate(0, 0, 1-days).UTC(), nil
}

func readScreenTimeHistory(ctx context.Context, deviceID uuid.UUID, start, now time.Time) ([]screenTimeSnapshotResponse, error) {
	// One cumulative report per device/day prevents repeated refreshes from
	// multiplying usage. Join entries in the same read for a consistent snapshot.
	rows, err := db.Pool.Query(ctx, `WITH daily AS (
        SELECT DISTINCT ON (range_start) id, range_start, captured_at, completed_at, device_timezone, total_foreground_ms
        FROM screen_time_requests WHERE device_id = $1 AND status = 'completed'
          AND range_start >= $2 AND range_start <= $3 AND captured_at <= $3
        ORDER BY range_start, captured_at DESC, completed_at DESC, id DESC
    ) SELECT d.id, d.range_start, d.captured_at, d.completed_at, d.device_timezone, d.total_foreground_ms,
        COALESCE((SELECT jsonb_agg(jsonb_build_object('package_name', e.package_name,
            'app_label', e.app_label, 'foreground_ms', e.foreground_ms, 'app_category', e.app_category)
            ORDER BY e.foreground_ms DESC, e.package_name) FROM screen_time_entries e WHERE e.request_id = d.id), '[]'::jsonb)
        FROM daily d ORDER BY d.range_start`, deviceID, start, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	snapshots := make([]screenTimeSnapshotResponse, 0)
	for rows.Next() {
		var snapshot screenTimeSnapshotResponse
		var entries []byte
		if err := rows.Scan(&snapshot.RequestID, &snapshot.DayStart, &snapshot.CapturedAt, &snapshot.CompletedAt,
			&snapshot.DeviceTimezone, &snapshot.TotalForegroundMS, &entries); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(entries, &snapshot.Entries); err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, rows.Err()
}
