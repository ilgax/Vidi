package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	userSwitchAlertType       = "android_user_switch"
	userSwitchAlertScore      = 4
	maxUserSwitchEvents       = 10
	maxUserSwitchDroppedCount = int64(1<<31 - 1)
	maxUserSwitchDurationMS   = int64((3650 * 24 * time.Hour) / time.Millisecond)
	maxUserSwitchFutureSkew   = 5 * time.Minute
	userSwitchRetention       = 30 * 24 * time.Hour
)

// UserSwitchEvent is the optional Android full-user transition report in a
// check-in. It deliberately carries no target-user identity.
type UserSwitchEvent struct {
	ClientEventID string     `json:"client_event_id"`
	BackgroundAt  time.Time  `json:"background_at"`
	ReturnedAt    *time.Time `json:"returned_at"`
	DurationMS    *int64     `json:"duration_ms"`
	Source        string     `json:"source"`
}

type UserSwitchAck struct {
	CommittedEventIDs    []string `json:"committed_event_ids"`
	AcceptedDroppedCount int64    `json:"accepted_dropped_count"`
}

type userSwitchEvent struct {
	id           uuid.UUID
	backgroundAt time.Time
	returnedAt   *time.Time
	durationMS   *int64
	source       string
}

type userSwitchSummary struct {
	AndroidUserState *string
	LastSwitchAt     *time.Time
	LastReturnAt     *time.Time
	LastReportedAt   *time.Time
	DroppedCount     int64
	SwitchCount30d   int64
}

type userSwitchPersistenceResult struct {
	Ack             UserSwitchAck
	Summary         userSwitchSummary
	AlertID         *uuid.UUID
	MaterialChanged bool
}

func decodeCheckinRequest(r *http.Request) (CheckinRequest, error) {
	var req CheckinRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return req, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return req, fmt.Errorf("multiple JSON values")
		}
		return req, err
	}
	return req, nil
}

func validateUserSwitchRequest(req CheckinRequest, now time.Time) ([]userSwitchEvent, int64, error) {
	if req.AndroidUserState != nil && !oneOf(*req.AndroidUserState, "foreground", "background", "unknown") {
		return nil, 0, fmt.Errorf("invalid android_user_state")
	}

	droppedCount := int64(0)
	if req.UserSwitchDroppedCount != nil {
		if *req.UserSwitchDroppedCount < 0 || *req.UserSwitchDroppedCount > maxUserSwitchDroppedCount {
			return nil, 0, fmt.Errorf("invalid user_switch_dropped_count")
		}
		droppedCount = *req.UserSwitchDroppedCount
	}
	if len(req.UserSwitchEvents) > maxUserSwitchEvents {
		return nil, 0, fmt.Errorf("too many user_switch_events")
	}
	if droppedCount > 0 && len(req.UserSwitchEvents) == 0 {
		return nil, 0, fmt.Errorf("user_switch_dropped_count requires user_switch_events")
	}

	validated := make([]userSwitchEvent, 0, len(req.UserSwitchEvents))
	seen := make(map[uuid.UUID]struct{}, len(req.UserSwitchEvents))
	var previousBackground time.Time
	var previousReturn *time.Time
	for index, raw := range req.UserSwitchEvents {
		id, err := uuid.Parse(raw.ClientEventID)
		if err != nil || id == uuid.Nil {
			return nil, 0, fmt.Errorf("invalid client_event_id at index %d", index)
		}
		if _, ok := seen[id]; ok {
			return nil, 0, fmt.Errorf("duplicate client_event_id at index %d", index)
		}
		seen[id] = struct{}{}
		if raw.BackgroundAt.IsZero() {
			return nil, 0, fmt.Errorf("missing background_at at index %d", index)
		}
		backgroundAt := raw.BackgroundAt.UTC().Truncate(time.Microsecond)
		if backgroundAt.After(now.UTC().Add(maxUserSwitchFutureSkew)) {
			return nil, 0, fmt.Errorf("background_at is in the future at index %d", index)
		}
		if !previousBackground.IsZero() && backgroundAt.Before(previousBackground) {
			return nil, 0, fmt.Errorf("user_switch_events are out of order")
		}
		if previousReturn == nil && index > 0 {
			return nil, 0, fmt.Errorf("user_switch_events contain a later switch while an interval is open")
		}

		var returnedAt *time.Time
		if raw.ReturnedAt != nil {
			value := raw.ReturnedAt.UTC().Truncate(time.Microsecond)
			if value.Before(backgroundAt) {
				return nil, 0, fmt.Errorf("returned_at precedes background_at at index %d", index)
			}
			if value.After(now.UTC().Add(maxUserSwitchFutureSkew)) {
				return nil, 0, fmt.Errorf("returned_at is in the future at index %d", index)
			}
			if previousReturn != nil && backgroundAt.Before(*previousReturn) {
				return nil, 0, fmt.Errorf("user_switch_events overlap")
			}
			returnedAt = &value
		}
		if raw.DurationMS != nil && raw.ReturnedAt == nil {
			return nil, 0, fmt.Errorf("duration_ms requires returned_at at index %d", index)
		}
		if raw.DurationMS != nil && (*raw.DurationMS < 0 || *raw.DurationMS > maxUserSwitchDurationMS) {
			return nil, 0, fmt.Errorf("invalid duration_ms at index %d", index)
		}
		if !oneOf(raw.Source, "broadcast", "state_check") {
			return nil, 0, fmt.Errorf("invalid source at index %d", index)
		}

		validated = append(validated, userSwitchEvent{
			id:           id,
			backgroundAt: backgroundAt,
			returnedAt:   returnedAt,
			durationMS:   raw.DurationMS,
			source:       raw.Source,
		})
		previousBackground = backgroundAt
		previousReturn = returnedAt
	}
	return validated, droppedCount, nil
}

func hasUserSwitchPayload(req CheckinRequest) bool {
	return req.AndroidUserState != nil || req.UserSwitchEvents != nil || req.UserSwitchDroppedCount != nil
}

func isUserSwitchValidationError(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	for _, marker := range []string{
		"invalid ", "too many", "duplicate", "conflicts", "requires ",
		"precedes", "future", "out of order", "overlap", "later switch", "requires user_switch_events",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func persistUserSwitchData(
	ctx context.Context,
	deviceID, studentID uuid.UUID,
	req CheckinRequest,
	now time.Time,
) (userSwitchPersistenceResult, error) {
	if !hasUserSwitchPayload(req) {
		return userSwitchPersistenceResult{}, nil
	}
	validated, droppedCount, err := validateUserSwitchRequest(req, now)
	if err != nil {
		return userSwitchPersistenceResult{}, err
	}

	result := userSwitchPersistenceResult{
		Ack: UserSwitchAck{
			CommittedEventIDs:    make([]string, 0, len(validated)),
			AcceptedDroppedCount: 0,
		},
	}
	for _, event := range validated {
		result.Ack.CommittedEventIDs = append(result.Ack.CommittedEventIDs, event.id.String())
	}

	err = withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx,
			"SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))",
			deviceID,
		); err != nil {
			return err
		}

		var currentState *string
		var currentSwitch, currentReported *time.Time
		if err := exec.QueryRow(ctx,
			`SELECT android_user_state, android_user_last_switch_at,
			        android_user_last_return_at, android_user_last_reported_at,
			        android_user_switch_dropped_count
			 FROM devices WHERE id = $1 FOR UPDATE`,
			deviceID,
		).Scan(&currentState, &currentSwitch, new(*time.Time), &currentReported, new(*int64)); err != nil {
			return err
		}

		materialChanged := false
		newSwitch := false
		var latestSwitch, latestReturn *time.Time
		for _, event := range validated {
			var existingBackground time.Time
			var existingReturn *time.Time
			var existingDuration *int64
			var existingSource string
			existingErr := exec.QueryRow(ctx,
				`SELECT background_at, returned_at, duration_ms, source
				 FROM android_user_switch_events
				 WHERE device_id = $1 AND client_event_id = $2`,
				deviceID, event.id,
			).Scan(&existingBackground, &existingReturn, &existingDuration, &existingSource)

			isNew := errors.Is(existingErr, pgx.ErrNoRows)
			if existingErr != nil && !isNew {
				return existingErr
			}
			if !isNew && (!existingBackground.UTC().Equal(event.backgroundAt) || existingSource != event.source) {
				return fmt.Errorf("client_event_id %s conflicts with existing event", event.id)
			}

			if isNew {
				if err := exec.QueryRow(ctx,
					`INSERT INTO android_user_switch_events
					 (device_id, client_event_id, background_at, returned_at,
					  duration_ms, source, first_reported_at, last_reported_at)
					 VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
					 ON CONFLICT (device_id, client_event_id) DO UPDATE SET
					  returned_at = COALESCE(android_user_switch_events.returned_at, EXCLUDED.returned_at),
					  duration_ms = COALESCE(android_user_switch_events.duration_ms, EXCLUDED.duration_ms),
					  last_reported_at = EXCLUDED.last_reported_at
					 RETURNING client_event_id`,
					deviceID, event.id, event.backgroundAt, event.returnedAt,
					event.durationMS, event.source, now.UTC(),
				).Scan(new(uuid.UUID)); err != nil {
					return err
				}
				materialChanged = true
				newSwitch = true
			} else {
				if existingReturn != nil && event.returnedAt != nil && !existingReturn.UTC().Equal(*event.returnedAt) {
					return fmt.Errorf("client_event_id %s conflicts with existing returned_at", event.id)
				}
				if existingDuration != nil && event.durationMS != nil && *existingDuration != *event.durationMS {
					return fmt.Errorf("client_event_id %s conflicts with existing duration_ms", event.id)
				}
				closesEvent := existingReturn == nil && event.returnedAt != nil
				addsDuration := existingDuration == nil && event.durationMS != nil
				if err := exec.QueryRow(ctx,
					`UPDATE android_user_switch_events
					 SET returned_at = COALESCE(returned_at, $3),
					     duration_ms = COALESCE(duration_ms, $4),
					     last_reported_at = $5
					 WHERE device_id = $1 AND client_event_id = $2
					 RETURNING client_event_id`,
					deviceID, event.id, event.returnedAt, event.durationMS, now.UTC(),
				).Scan(new(uuid.UUID)); err != nil {
					return err
				}
				if closesEvent || addsDuration {
					materialChanged = true
				}
			}

			if incidentsActive.Load() {
				// Queue alongside source persistence. Closed legacy replays alone do not backfill.
				eligible := isNew || (existingReturn == nil && event.returnedAt != nil)
				if _, err := exec.Exec(ctx, `INSERT INTO incident_switch_projection(device_id,client_event_id)
                  SELECT $1,$2 WHERE $3 OR EXISTS(SELECT 1 FROM incident_switch_projection WHERE device_id=$1 AND client_event_id=$2)
                  ON CONFLICT(device_id,client_event_id) DO UPDATE SET pending=true,updated_at=now()
                  WHERE $4`, deviceID, event.id, eligible, eligible || (existingDuration == nil && event.durationMS != nil)); err != nil {
					return err
				}
			}

			if latestSwitch == nil || event.backgroundAt.After(*latestSwitch) {
				value := event.backgroundAt
				latestSwitch = &value
			}
			if event.returnedAt != nil && (latestReturn == nil || event.returnedAt.After(*latestReturn)) {
				value := *event.returnedAt
				latestReturn = &value
			}
		}

		effectiveState := req.AndroidUserState
		if (currentReported != nil && now.Before(*currentReported)) || (latestSwitch != nil && currentSwitch != nil && latestSwitch.Before(*currentSwitch) && (latestReturn == nil || latestReturn.Before(*currentSwitch))) {
			effectiveState = nil // A delayed older interval cannot overwrite a newer current state.
		}
		if effectiveState != nil && (currentState == nil || *currentState != *effectiveState) {
			materialChanged = true
		}

		result.Ack.AcceptedDroppedCount = droppedCount
		acceptedDroppedDelta := int64(0)
		if newSwitch {
			acceptedDroppedDelta = droppedCount
			if droppedCount > 0 {
				materialChanged = true
			}
		}

		if err := exec.QueryRow(ctx,
			`UPDATE devices
				 SET android_user_state = COALESCE($2, android_user_state),
				     android_user_last_switch_at = CASE
				       WHEN $3::timestamptz IS NULL THEN android_user_last_switch_at
				       WHEN android_user_last_switch_at IS NULL OR android_user_last_switch_at < $3 THEN $3
				       ELSE android_user_last_switch_at END,
				     android_user_last_return_at = CASE
				       WHEN $4::timestamptz IS NULL THEN android_user_last_return_at
				       WHEN android_user_last_return_at IS NULL OR android_user_last_return_at < $4 THEN $4
				       ELSE android_user_last_return_at END,
			     android_user_last_reported_at = $5,
			     android_user_switch_dropped_count = COALESCE(android_user_switch_dropped_count, 0) + $6
				 WHERE id = $1
				 RETURNING android_user_state, android_user_last_switch_at,
				           android_user_last_return_at, android_user_last_reported_at,
				           COALESCE(android_user_switch_dropped_count, 0)`,
			deviceID, effectiveState, latestSwitch, latestReturn, now.UTC(), acceptedDroppedDelta,
		).Scan(
			&result.Summary.AndroidUserState, &result.Summary.LastSwitchAt,
			&result.Summary.LastReturnAt, &result.Summary.LastReportedAt,
			&result.Summary.DroppedCount,
		); err != nil {
			return err
		}
		if err := exec.QueryRow(ctx,
			`SELECT count(*) FROM android_user_switch_events
			 WHERE device_id = $1 AND background_at >= $2`,
			deviceID, now.UTC().Add(-userSwitchRetention),
		).Scan(&result.Summary.SwitchCount30d); err != nil {
			return err
		}

		if newSwitch && !incidentsActive.Load() {
			alertID := uuid.New()
			alertErr := exec.QueryRow(ctx,
				`INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged)
				 VALUES ($1, $2, $3, $4, $5, false)
				 ON CONFLICT (device_id, type)
				 WHERE resolved_at IS NULL AND type = 'android_user_switch'
				 DO NOTHING
				 RETURNING id`,
				alertID, deviceID, userSwitchAlertType, userSwitchAlertScore, now.UTC(),
			).Scan(&alertID)
			switch {
			case alertErr == nil:
				result.AlertID = &alertID
			case errors.Is(alertErr, pgx.ErrNoRows):
			default:
				return alertErr
			}
		}
		result.MaterialChanged = materialChanged
		return nil
	})
	if err != nil {
		return userSwitchPersistenceResult{}, err
	}
	if incidentsActive.Load() {
		if err := projectCompletedUserSwitches(ctx, &deviceID); err != nil {
			slog.Warn("user switch history projection deferred", "device_id", deviceID, "err", err)
		}
	}
	if result.AlertID != nil {
		broadcastUserSwitchAlert(ctx, studentID, deviceID, *result.AlertID, now)
	}
	if result.MaterialChanged {
		if incidentsActive.Load() && result.Summary.AndroidUserState != nil && *result.Summary.AndroidUserState != "unknown" {
			observeDeviceCondition(ctx, deviceID, studentID, "android_user_switch", *result.Summary.AndroidUserState == "foreground", false, false)
		}
		broadcastUserSwitchSummary(ctx, studentID, deviceID, result.Summary)
	}
	return result, nil
}

func optionalRFC3339(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.UTC().Format(time.RFC3339)
	return &formatted
}

func userSwitchSummaryPayload(deviceID uuid.UUID, summary userSwitchSummary) map[string]any {
	return map[string]any{
		"device_id":          deviceID.String(),
		"android_user_state": summary.AndroidUserState,
		"last_switch_at":     optionalRFC3339(summary.LastSwitchAt),
		"last_return_at":     optionalRFC3339(summary.LastReturnAt),
		"last_reported_at":   optionalRFC3339(summary.LastReportedAt),
		"dropped_count":      summary.DroppedCount,
		"switch_count_30d":   summary.SwitchCount30d,
	}
}

func broadcastUserSwitchSummary(ctx context.Context, studentID, deviceID uuid.UUID, summary userSwitchSummary) {
	teacherID, ok := teacherIDForStudent(ctx, studentID)
	if !ok {
		return
	}
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(map[string]any{
		"type": userSwitchAlertType,
		"data": userSwitchSummaryPayload(deviceID, summary),
	}))
}

// broadcastUserSwitchAlert sends the ordinary WebSocket alert shape without
// invoking BroadcastAlert, whose high-score path also sends teacher FCM.
func broadcastUserSwitchAlert(ctx context.Context, studentID, deviceID, alertID uuid.UUID, triggeredAt time.Time) {
	teacherID, ok := teacherIDForStudent(ctx, studentID)
	if !ok {
		return
	}
	GlobalHub.Broadcast(teacherID.String(), MustMarshal(map[string]any{
		"type": "alert",
		"data": map[string]any{
			"id":           alertID.String(),
			"device_id":    deviceID.String(),
			"type":         userSwitchAlertType,
			"score":        userSwitchAlertScore,
			"triggered_at": triggeredAt.UTC().Format(time.RFC3339),
			"acknowledged": false,
		},
	}))
}

type userSwitchHistoryEvent struct {
	ClientEventID string  `json:"client_event_id"`
	BackgroundAt  string  `json:"background_at"`
	ReturnedAt    *string `json:"returned_at"`
	DurationMS    *int64  `json:"duration_ms"`
	Source        string  `json:"source"`
}

func HandleTeacherGetUserSwitches(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 || parsed > 100 {
			http.Error(w, "limit must be between 1 and 100", http.StatusBadRequest)
			return
		}
		limit = parsed
	}

	owned, err := deviceOwned(r.Context(), dbForContext(r.Context()), deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var (
		state, lastSwitch, lastReturn, lastReported *string
		droppedCount, switchCount                   int64
	)
	var lastSwitchValue, lastReturnValue, lastReportedValue *time.Time
	if err := dbForContext(r.Context()).QueryRow(r.Context(),
		`SELECT android_user_state, android_user_last_switch_at,
		        android_user_last_return_at, android_user_last_reported_at,
		        COALESCE(android_user_switch_dropped_count, 0),
		        (SELECT count(*) FROM android_user_switch_events e
		         WHERE e.device_id = d.id AND e.background_at >= now() - INTERVAL '30 days')
		 FROM devices d WHERE d.id = $1`, deviceID,
	).Scan(&state, &lastSwitchValue, &lastReturnValue, &lastReportedValue, &droppedCount, &switchCount); err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	lastSwitch = optionalRFC3339(lastSwitchValue)
	lastReturn = optionalRFC3339(lastReturnValue)
	lastReported = optionalRFC3339(lastReportedValue)

	rows, err := dbForContext(r.Context()).Query(r.Context(),
		`SELECT client_event_id, background_at, returned_at, duration_ms, source
		 FROM android_user_switch_events
		 WHERE device_id = $1
		   AND (returned_at IS NULL OR background_at >= now() - INTERVAL '30 days')
		 ORDER BY background_at DESC LIMIT $2`,
		deviceID, limit,
	)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	events := make([]userSwitchHistoryEvent, 0, limit)
	for rows.Next() {
		var id uuid.UUID
		var backgroundAt time.Time
		var returnedAt *time.Time
		var durationMS *int64
		var source string
		if err := rows.Scan(&id, &backgroundAt, &returnedAt, &durationMS, &source); err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		events = append(events, userSwitchHistoryEvent{
			ClientEventID: id.String(),
			BackgroundAt:  backgroundAt.UTC().Format(time.RFC3339),
			ReturnedAt:    optionalRFC3339(returnedAt),
			DurationMS:    durationMS,
			Source:        source,
		})
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"android_user_state": state,
		"last_switch_at":     lastSwitch,
		"last_return_at":     lastReturn,
		"last_reported_at":   lastReported,
		"dropped_count":      droppedCount,
		"switch_count_30d":   switchCount,
		"events":             events,
	})
}

func CleanupUserSwitchEvents(ctx context.Context, now time.Time) error {
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx,
			`DELETE FROM android_user_switch_events
			 WHERE returned_at IS NOT NULL
			   AND last_reported_at < $1::timestamptz - INTERVAL '30 days'`,
			now.UTC(),
		); err != nil {
			return err
		}
		_, err := exec.Exec(ctx,
			`UPDATE devices d
			 SET android_user_state = NULL,
			     android_user_last_switch_at = NULL,
			     android_user_last_return_at = NULL,
			     android_user_last_reported_at = NULL,
			     android_user_switch_dropped_count = NULL
			 WHERE NOT EXISTS (
			       SELECT 1 FROM android_user_switch_events e WHERE e.device_id = d.id
			   )
			   AND d.android_user_last_reported_at IS NOT NULL
			   AND d.android_user_last_reported_at < $1::timestamptz - INTERVAL '30 days'
			   AND (d.android_user_state IS NOT NULL
			        OR d.android_user_last_switch_at IS NOT NULL
			        OR d.android_user_last_return_at IS NOT NULL
			        OR d.android_user_last_reported_at IS NOT NULL
			        OR d.android_user_switch_dropped_count IS NOT NULL)`,
			now.UTC(),
		)
		return err
	})
}
