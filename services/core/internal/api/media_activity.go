package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	mediaActivityRetention     = 30 * 24 * time.Hour
	mediaActivityBodyLimit     = 256 * 1024
	mediaActivityMaxActivities = 50
	// Per-request interval cap. Must match Android's
	// MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST; the client chunks longer
	// logical activities across requests instead of truncating them.
	mediaActivityMaxIntervals  = 400
	mediaActivityMaxRunes      = 256
	mediaActivityFutureSkew    = 5 * time.Minute
	mediaActivityMaxDurationMS = int64(30 * 24 * 60 * 60 * 1000)
	// A legitimate continuous PLAYING interval cannot exceed the default
	// activity retention horizon; Android never splits a continuous session.
	mediaActivityMaxIntervalMS     = int64(30 * 24 * 60 * 60 * 1000)
	mediaActivityIntervalSlackMS   = int64(1000)
	mediaActivityMaxEndReasonRunes = 32
)

var mediaActivityEarliest = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)

type mediaActivityIntervalInput struct {
	ClientIntervalID string    `json:"client_interval_id"`
	StartedAt        time.Time `json:"started_at"`
	EndedAt          time.Time `json:"ended_at"`
	PlayedMS         int64     `json:"played_ms"`
	EndReason        string    `json:"end_reason"`
}

type mediaActivityInput struct {
	ClientActivityID  string                       `json:"client_activity_id"`
	PackageName       string                       `json:"package_name"`
	AppName           string                       `json:"app_name"`
	Title             *string                      `json:"title"`
	Creator           *string                      `json:"creator"`
	Subtitle          *string                      `json:"subtitle"`
	ArtworkSHA256     *string                      `json:"artwork_sha256"`
	AppIconSHA256     *string                      `json:"app_icon_sha256"`
	MediaDurationMS   *int64                       `json:"media_duration_ms"`
	ObservedPlayingMS int64                        `json:"observed_playing_ms"`
	Intervals         []mediaActivityIntervalInput `json:"intervals"`
}

type mediaActivityCheckinRequest struct {
	Activities []mediaActivityInput `json:"activities"`
}

type normalizedMediaInterval struct {
	ID        uuid.UUID
	StartedAt time.Time
	EndedAt   time.Time
	PlayedMS  int64
	EndReason string
}

type normalizedMediaActivity struct {
	ClientActivityID uuid.UUID
	PackageName      string
	AppName          string
	Title            *string
	Creator          *string
	Subtitle         *string
	ArtworkSHA256    *string
	AppIconSHA256    *string
	MediaDurationMS  *int64
	Intervals        []normalizedMediaInterval
}

type mediaActivityIngestResult struct {
	CommittedActivityIDs []string `json:"committed_activity_ids"`
	RejectedActivityIDs  []string `json:"rejected_activity_ids"`
	CommittedIntervalIDs []string `json:"committed_interval_ids"`
	RejectedIntervalIDs  []string `json:"rejected_interval_ids"`
}

func newMediaActivityIngestResult() mediaActivityIngestResult {
	return mediaActivityIngestResult{
		CommittedActivityIDs: make([]string, 0),
		RejectedActivityIDs:  make([]string, 0),
		CommittedIntervalIDs: make([]string, 0),
		RejectedIntervalIDs:  make([]string, 0),
	}
}

func HandleMediaActivityCheckin(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, mediaActivityBodyLimit)
	deviceID, ok := deviceIDFromCheckin(w, r)
	if !ok {
		return
	}
	// The generation is an enrollment-instance identifier, not a replacement
	// credential: X-Device-ID still authenticates the request, and the
	// generation must match what is currently stored for that device.
	generationHeader := strings.TrimSpace(r.Header.Get("X-Vidi-Enrollment-Generation"))
	if generationHeader == "" {
		http.Error(w, "missing enrollment generation", http.StatusBadRequest)
		return
	}
	enrollmentGeneration, err := uuid.Parse(generationHeader)
	if err != nil || enrollmentGeneration == uuid.Nil {
		http.Error(w, "invalid enrollment generation", http.StatusBadRequest)
		return
	}
	var body mediaActivityCheckinRequest
	if err := decodeSingleJSON(r, &body); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid request body", http.StatusBadRequest)
		}
		return
	}
	if len(body.Activities) > mediaActivityMaxActivities {
		http.Error(w, "too many media activities", http.StatusBadRequest)
		return
	}

	// The authoritative device/generation check runs inside the persistence
	// transaction with a row lock, so media ingestion and enrollment
	// removal/reactivation serialize on the device row. The preflight query is
	// deliberately gone: a check outside the transaction could be invalidated by a
	// reactivation before the insert commits.
	now := time.Now().UTC()
	valid, rejectedActivities, rejectedIntervals := classifyMediaActivities(body.Activities, now)
	result, err := persistMediaActivities(r.Context(), deviceID, enrollmentGeneration, valid)
	if err != nil {
		switch {
		case errors.Is(err, errMediaActivityDeviceNotFound):
			http.Error(w, "device not found", http.StatusNotFound)
		case errors.Is(err, errMediaActivityStaleGeneration):
			slog.Info("media-activity: stale enrollment generation", "device_id", deviceID)
			http.Error(w, "stale enrollment generation", http.StatusConflict)
		default:
			slog.Error("media-activity: batch persistence failed", "device_id", deviceID, "err", err)
			http.Error(w, "media activity persistence unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	result.RejectedActivityIDs = append(result.RejectedActivityIDs, rejectedActivities...)
	result.RejectedIntervalIDs = append(result.RejectedIntervalIDs, rejectedIntervals...)

	slog.Debug("media-activity: batch persisted",
		"device_id", deviceID,
		"activities", len(result.CommittedActivityIDs),
		"intervals", len(result.CommittedIntervalIDs),
		"rejected_activities", len(result.RejectedActivityIDs),
		"rejected_intervals", len(result.RejectedIntervalIDs),
	)
	writeJSON(w, http.StatusOK, result)
}

// classifyMediaActivities validates and normalizes a device batch. Activity
// metadata failures and interval failures are reported separately so one bad
// interval never poisons valid siblings and every interval ends up either
// committed or explicitly rejected.
func classifyMediaActivities(
	inputs []mediaActivityInput,
	now time.Time,
) ([]normalizedMediaActivity, []string, []string) {
	valid := make([]normalizedMediaActivity, 0, len(inputs))
	rejectedActivities := make([]string, 0)
	rejectedIntervals := make([]string, 0)
	seenActivities := make(map[uuid.UUID]struct{}, len(inputs))

	for _, input := range inputs {
		activityID, err := uuid.Parse(strings.TrimSpace(input.ClientActivityID))
		if err != nil || activityID == uuid.Nil {
			appendRejectedMediaID(&rejectedActivities, input.ClientActivityID)
			continue
		}
		if _, exists := seenActivities[activityID]; exists {
			appendRejectedMediaID(&rejectedActivities, input.ClientActivityID)
			continue
		}
		normalized, activityRejectedIntervals, ok := normalizeMediaActivity(input, activityID, now)
		if !ok {
			for _, intervalID := range activityRejectedIntervals {
				appendRejectedMediaID(&rejectedIntervals, intervalID)
			}
			appendRejectedMediaID(&rejectedActivities, input.ClientActivityID)
			continue
		}
		seenActivities[activityID] = struct{}{}
		for _, intervalID := range activityRejectedIntervals {
			appendRejectedMediaID(&rejectedIntervals, intervalID)
		}
		valid = append(valid, normalized)
	}
	return valid, rejectedActivities, rejectedIntervals
}

// normalizeMediaActivity returns the normalized activity, the identifiers of
// intervals that were explicitly rejected, and whether the activity itself can
// be persisted with at least one valid interval.
func normalizeMediaActivity(
	input mediaActivityInput,
	activityID uuid.UUID,
	now time.Time,
) (normalizedMediaActivity, []string, bool) {
	rejectedIntervals := make([]string, 0, len(input.Intervals))
	for _, hash := range []*string{input.ArtworkSHA256, input.AppIconSHA256} {
		if hash != nil && !validMediaAssetHash(*hash) {
			return normalizedMediaActivity{}, rejectedIntervals, false
		}
	}
	packageName := strings.TrimSpace(input.PackageName)
	if !validMediaActivityText(packageName, mediaActivityMaxRunes) {
		return normalizedMediaActivity{}, rejectedIntervals, false
	}
	appName := strings.TrimSpace(input.AppName)
	if !validMediaActivityText(appName, mediaActivityMaxRunes) {
		appName = packageName
	}
	title, ok := normalizedMediaText(input.Title)
	if !ok {
		return normalizedMediaActivity{}, rejectedIntervals, false
	}
	creator, ok := normalizedMediaText(input.Creator)
	if !ok {
		return normalizedMediaActivity{}, rejectedIntervals, false
	}
	subtitle, ok := normalizedMediaText(input.Subtitle)
	if !ok {
		return normalizedMediaActivity{}, rejectedIntervals, false
	}
	if input.MediaDurationMS != nil &&
		(*input.MediaDurationMS < 0 || *input.MediaDurationMS > mediaActivityMaxDurationMS) {
		return normalizedMediaActivity{}, rejectedIntervals, false
	}
	if input.ObservedPlayingMS < 0 || len(input.Intervals) > mediaActivityMaxIntervals {
		return normalizedMediaActivity{}, rejectedIntervals, false
	}

	normalized := normalizedMediaActivity{
		ClientActivityID: activityID,
		PackageName:      packageName,
		AppName:          appName,
		Title:            title,
		Creator:          creator,
		Subtitle:         subtitle,
		MediaDurationMS:  input.MediaDurationMS,
		ArtworkSHA256:    input.ArtworkSHA256,
		AppIconSHA256:    input.AppIconSHA256,
	}
	intervals := make([]normalizedMediaInterval, 0, len(input.Intervals))
	for _, raw := range input.Intervals {
		interval, valid := normalizeMediaInterval(raw, now)
		if !valid {
			appendRejectedMediaID(&rejectedIntervals, raw.ClientIntervalID)
			continue
		}
		intervals = append(intervals, interval)
	}
	if len(intervals) == 0 {
		return normalizedMediaActivity{}, rejectedIntervals, false
	}
	normalized.Intervals = intervals
	return normalized, rejectedIntervals, true
}

func normalizeMediaInterval(
	input mediaActivityIntervalInput,
	now time.Time,
) (normalizedMediaInterval, bool) {
	intervalID, err := uuid.Parse(strings.TrimSpace(input.ClientIntervalID))
	if err != nil || intervalID == uuid.Nil {
		return normalizedMediaInterval{}, false
	}
	startedAt := input.StartedAt.UTC()
	endedAt := input.EndedAt.UTC()
	if startedAt.IsZero() || endedAt.IsZero() {
		return normalizedMediaInterval{}, false
	}
	if !startedAt.Before(endedAt) {
		return normalizedMediaInterval{}, false
	}
	if startedAt.Before(mediaActivityEarliest) {
		return normalizedMediaInterval{}, false
	}
	if input.PlayedMS < 0 || input.PlayedMS > mediaActivityMaxIntervalMS {
		return normalizedMediaInterval{}, false
	}
	maxPlayedMS := endedAt.Sub(startedAt).Milliseconds() + mediaActivityIntervalSlackMS
	if input.PlayedMS > maxPlayedMS {
		return normalizedMediaInterval{}, false
	}
	endReason := strings.TrimSpace(input.EndReason)
	if !validMediaActivityEndReason(endReason) {
		return normalizedMediaInterval{}, false
	}
	// Monotonic PLAYING duration is authoritative. The effective span always
	// matches played_ms so a wall-clock jump can neither fabricate nor remove
	// Media Time, while the interval still clips against wall-clock ranges.
	effectiveEndedAt := startedAt.Add(time.Duration(max(input.PlayedMS, 1)) * time.Millisecond)
	if effectiveEndedAt.After(now.Add(mediaActivityFutureSkew)) {
		return normalizedMediaInterval{}, false
	}
	// Already-expired intervals are rejected instead of briefly stored and
	// waiting for the hourly retention pass.
	if effectiveEndedAt.Before(now.Add(-mediaActivityRetention)) {
		return normalizedMediaInterval{}, false
	}
	return normalizedMediaInterval{
		ID:        intervalID,
		StartedAt: startedAt,
		EndedAt:   effectiveEndedAt,
		PlayedMS:  input.PlayedMS,
		EndReason: endReason,
	}, true
}

func validMediaActivityText(value string, maxRunes int) bool {
	if value == "" || utf8.RuneCountInString(value) > maxRunes {
		return false
	}
	return !strings.ContainsAny(value, "\x00\r\n")
}

// normalizedMediaText trims an optional metadata string, treats blank as
// absent, and enforces the defensive length bound without splitting Unicode.
func normalizedMediaText(value *string) (*string, bool) {
	if value == nil {
		return nil, true
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil, true
	}
	// PostgreSQL text rejects NUL; accepting it would fail the whole batch on
	// every retry instead of rejecting only this activity.
	if utf8.RuneCountInString(trimmed) > mediaActivityMaxRunes || strings.ContainsRune(trimmed, 0) {
		return nil, false
	}
	return &trimmed, true
}

func validMediaActivityEndReason(value string) bool {
	if value == "" || utf8.RuneCountInString(value) > mediaActivityMaxEndReasonRunes {
		return false
	}
	for index, char := range value {
		if char == '_' || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			if index == 0 && (char < 'a' || char > 'z') {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func appendRejectedMediaID(rejected *[]string, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 128 || slices.Contains(*rejected, trimmed) {
		return
	}
	*rejected = append(*rejected, trimmed)
}

var (
	errMediaActivityPersist         = errors.New("media activity persistence failed")
	errMediaActivityDeviceNotFound  = errors.New("media activity device not found")
	errMediaActivityStaleGeneration = errors.New("media activity stale enrollment generation")
)

// lockAndVerifyMediaDevice takes the authoritative device row lock and checks
// presence/removal plus the enrollment generation inside the caller's
// transaction. Enrollment/reactivation updates the same row transactionally,
// so the two lifecycles serialize and a stale batch can never be inserted
// after a reactivation commits.
func lockAndVerifyMediaDevice(
	ctx context.Context,
	executor sqlExecutor,
	deviceID uuid.UUID,
	expectedGeneration uuid.UUID,
) error {
	var studentID uuid.UUID
	var deviceGeneration uuid.UUID
	err := executor.QueryRow(ctx,
		`SELECT student_id, media_enrollment_generation
		 FROM devices
		 WHERE id = $1 AND removed_at IS NULL
		 FOR UPDATE`, deviceID,
	).Scan(&studentID, &deviceGeneration)
	if err != nil {
		if isNoRows(err) {
			return errMediaActivityDeviceNotFound
		}
		return err
	}
	if deviceGeneration != expectedGeneration {
		return errMediaActivityStaleGeneration
	}
	return nil
}

func persistMediaActivities(
	ctx context.Context,
	deviceID uuid.UUID,
	enrollmentGeneration uuid.UUID,
	activities []normalizedMediaActivity,
) (mediaActivityIngestResult, error) {
	result := newMediaActivityIngestResult()
	err := withDBTransaction(ctx, func(executor sqlExecutor) error {
		if err := lockAndVerifyMediaDevice(ctx, executor, deviceID, enrollmentGeneration); err != nil {
			return err
		}
		if len(activities) == 0 {
			return nil
		}
		for _, activity := range activities {
			activityRowID, identityConflict, err := upsertMediaActivity(ctx, executor, deviceID, activity)
			if err != nil {
				return err
			}
			if identityConflict {
				result.RejectedActivityIDs = append(
					result.RejectedActivityIDs, activity.ClientActivityID.String(),
				)
				// Report the intervals too so the client can drop them and
				// never strands an interval in neither committed nor rejected.
				for _, interval := range activity.Intervals {
					result.RejectedIntervalIDs = append(
						result.RejectedIntervalIDs, interval.ID.String(),
					)
				}
				continue
			}
			for _, interval := range activity.Intervals {
				if _, err := executor.Exec(ctx,
					`INSERT INTO media_activity_intervals
					 (id, client_interval_id, media_activity_id, device_id, started_at, ended_at, played_ms, end_reason)
					 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
					 ON CONFLICT (media_activity_id, client_interval_id) DO NOTHING`,
					uuid.New(), interval.ID, activityRowID, deviceID,
					interval.StartedAt, interval.EndedAt, interval.PlayedMS, interval.EndReason,
				); err != nil {
					return err
				}
				result.CommittedIntervalIDs = append(
					result.CommittedIntervalIDs, interval.ID.String(),
				)
			}
			if _, err := executor.Exec(ctx,
				`UPDATE media_activities a SET
				     first_started_at = s.first_started_at,
				     last_ended_at = s.last_ended_at,
				     observed_playing_ms = s.observed_playing_ms,
				     title = COALESCE(a.title, $2),
				     creator = COALESCE(a.creator, $3),
				     subtitle = COALESCE(a.subtitle, $4),
				     media_duration_ms = COALESCE(a.media_duration_ms, $5),
				     app_name = COALESCE(NULLIF(a.app_name, ''), $6),
				     artwork_sha256 = COALESCE($7, a.artwork_sha256),
				     app_icon_sha256 = COALESCE($8, a.app_icon_sha256),
				     updated_at = now()
				 FROM (
				     SELECT MIN(started_at) AS first_started_at,
				            MAX(ended_at) AS last_ended_at,
				            COALESCE(SUM(played_ms), 0) AS observed_playing_ms
				     FROM media_activity_intervals
				     WHERE media_activity_id = $1
				 ) s
				 WHERE a.id = $1`,
				activityRowID, activity.Title, activity.Creator, activity.Subtitle,
				activity.MediaDurationMS, activity.AppName, activity.ArtworkSHA256, activity.AppIconSHA256,
			); err != nil {
				return err
			}
			result.CommittedActivityIDs = append(
				result.CommittedActivityIDs, activity.ClientActivityID.String(),
			)
		}
		return nil
	})
	if err != nil {
		return newMediaActivityIngestResult(), errors.Join(errMediaActivityPersist, err)
	}
	return result, nil
}

// upsertMediaActivity locates the logical activity by its stable client ID and
// rejects identity conflicts (package or title changes) instead of mutating the
// original merge identity. Client activity-level durations are recomputed from
// intervals by the caller and are never trusted as the only source of truth.
func upsertMediaActivity(
	ctx context.Context,
	executor sqlExecutor,
	deviceID uuid.UUID,
	activity normalizedMediaActivity,
) (uuid.UUID, bool, error) {
	var activityRowID uuid.UUID
	var existingPackage string
	var existingTitle *string
	err := executor.QueryRow(ctx,
		`SELECT id, package_name, title FROM media_activities
		 WHERE device_id = $1 AND client_activity_id = $2 FOR UPDATE`,
		deviceID, activity.ClientActivityID,
	).Scan(&activityRowID, &existingPackage, &existingTitle)
	if err == nil {
		return activityRowID, mediaActivityIdentityConflicts(existingPackage, existingTitle, activity), nil
	}
	if !isNoRows(err) {
		return uuid.Nil, false, err
	}

	newActivityID := uuid.New()
	firstStartedAt, lastEndedAt, observedPlayingMS := mediaActivityBounds(activity.Intervals)
	tag, err := executor.Exec(ctx,
		`INSERT INTO media_activities
		 (id, client_activity_id, device_id, package_name, app_name, title, creator, subtitle,
		  media_duration_ms, first_started_at, last_ended_at, observed_playing_ms)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		 ON CONFLICT (device_id, client_activity_id) DO NOTHING`,
		newActivityID, activity.ClientActivityID, deviceID, activity.PackageName, activity.AppName,
		activity.Title, activity.Creator, activity.Subtitle, activity.MediaDurationMS,
		firstStartedAt, lastEndedAt, observedPlayingMS,
	)
	if err != nil {
		return uuid.Nil, false, err
	}
	if tag.RowsAffected() == 1 {
		return newActivityID, false, nil
	}

	// A concurrent batch inserted the same stable activity ID. Lock and treat
	// it exactly like a retry of the original insert.
	err = executor.QueryRow(ctx,
		`SELECT id, package_name, title FROM media_activities
		 WHERE device_id = $1 AND client_activity_id = $2 FOR UPDATE`,
		deviceID, activity.ClientActivityID,
	).Scan(&activityRowID, &existingPackage, &existingTitle)
	if isNoRows(err) {
		return uuid.Nil, true, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	return activityRowID, mediaActivityIdentityConflicts(existingPackage, existingTitle, activity), nil
}

func mediaActivityIdentityConflicts(
	existingPackage string,
	existingTitle *string,
	activity normalizedMediaActivity,
) bool {
	if existingPackage != activity.PackageName {
		return true
	}
	if existingTitle != nil && activity.Title != nil && *existingTitle != *activity.Title {
		return true
	}
	return false
}

func mediaActivityBounds(intervals []normalizedMediaInterval) (time.Time, time.Time, int64) {
	firstStartedAt := intervals[0].StartedAt
	lastEndedAt := intervals[0].EndedAt
	var observedPlayingMS int64
	for _, interval := range intervals {
		if interval.StartedAt.Before(firstStartedAt) {
			firstStartedAt = interval.StartedAt
		}
		if interval.EndedAt.After(lastEndedAt) {
			lastEndedAt = interval.EndedAt
		}
		observedPlayingMS += interval.PlayedMS
	}
	return firstStartedAt, lastEndedAt, observedPlayingMS
}
