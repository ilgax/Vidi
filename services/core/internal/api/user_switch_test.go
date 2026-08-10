package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestValidateUserSwitchRequestRejectsInvalidFields(t *testing.T) {
	now := time.Now().UTC()
	background := now.Add(-time.Hour)
	returned := now.Add(-30 * time.Minute)
	id := uuid.NewString()

	valid := func() CheckinRequest {
		return CheckinRequest{UserSwitchEvents: []UserSwitchEvent{{
			ClientEventID: id,
			BackgroundAt:  background,
			ReturnedAt:    &returned,
			DurationMS:    ptr(int64(30 * time.Minute / time.Millisecond)),
			Source:        "broadcast",
		}}}
	}

	tests := []struct {
		name string
		edit func(*CheckinRequest)
	}{
		{"invalid state", func(req *CheckinRequest) { value := "other"; req.AndroidUserState = &value }},
		{"invalid uuid", func(req *CheckinRequest) { req.UserSwitchEvents[0].ClientEventID = "bad" }},
		{"invalid source", func(req *CheckinRequest) { req.UserSwitchEvents[0].Source = "manual" }},
		{"duration on open interval", func(req *CheckinRequest) {
			req.UserSwitchEvents[0].ReturnedAt = nil
		}},
		{"negative duration", func(req *CheckinRequest) { req.UserSwitchEvents[0].DurationMS = ptr(int64(-1)) }},
		{"reversed timestamps", func(req *CheckinRequest) {
			value := background.Add(-time.Minute)
			req.UserSwitchEvents[0].ReturnedAt = &value
		}},
		{"excess batch", func(req *CheckinRequest) {
			req.UserSwitchEvents = make([]UserSwitchEvent, maxUserSwitchEvents+1)
		}},
		{"excessive overflow", func(req *CheckinRequest) {
			value := maxUserSwitchDroppedCount + 1
			req.UserSwitchDroppedCount = &value
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := valid()
			test.edit(&req)
			if _, _, err := validateUserSwitchRequest(req, now); err == nil {
				t.Fatalf("expected validation error")
			}
		})
	}
}

func TestValidateUserSwitchRequestAcceptsLargeOverflowAndLongDuration(t *testing.T) {
	now := time.Now().UTC()
	background := now.Add(-8 * 24 * time.Hour)
	returned := background.Add(8*24*time.Hour - time.Hour)
	dropped := int64(65)
	duration := int64(returned.Sub(background) / time.Millisecond)
	req := CheckinRequest{
		UserSwitchDroppedCount: &dropped,
		UserSwitchEvents: []UserSwitchEvent{{
			ClientEventID: uuid.NewString(),
			BackgroundAt:  background,
			ReturnedAt:    &returned,
			DurationMS:    &duration,
			Source:        "state_check",
		}},
	}
	if _, accepted, err := validateUserSwitchRequest(req, now); err != nil || accepted != dropped {
		t.Fatalf("long-lived event/overflow rejected: accepted=%d err=%v", accepted, err)
	}
}

func TestCheckinWithoutUserSwitchFieldsRemainsBackwardCompatible(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", strings.NewReader(`{"os_version":"35","model":"tablet"}`))
	decoded, err := decodeCheckinRequest(req)
	if err != nil {
		t.Fatalf("legacy check-in body rejected: %v", err)
	}
	if hasUserSwitchPayload(decoded) {
		t.Fatalf("legacy check-in unexpectedly enabled user-switch persistence")
	}
}

func TestCheckinBodyLimitIsExactly8KiB(t *testing.T) {
	const limit = 8 * 1024
	prefix, suffix := `{"name":"`, `"}`
	exactBody := prefix + strings.Repeat("x", limit-len(prefix)-len(suffix)) + suffix
	request := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", strings.NewReader(exactBody))
	limitBody(httptest.NewRecorder(), request, limit)
	if _, err := decodeCheckinRequest(request); err != nil {
		t.Fatalf("exactly 8 KiB check-in body rejected: %v", err)
	}

	oversized := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", strings.NewReader(exactBody+"x"))
	limitBody(httptest.NewRecorder(), oversized, limit)
	_, err := decodeCheckinRequest(oversized)
	var maxErr *http.MaxBytesError
	if !errors.As(err, &maxErr) {
		t.Fatalf("oversized body error = %v, want MaxBytesError", err)
	}
}

func TestUserSwitchRetryAndManualAlertLifecycle(t *testing.T) {
	deviceID, studentID, teacherID := uuid.New(), uuid.New(), uuid.New()
	database := newUserSwitchTestDB(deviceID, studentID, teacherID)
	originalPool, originalHub := db.Pool, GlobalHub
	db.Pool = database
	GlobalHub = NewHub()
	client := &Client{TeacherID: teacherID.String(), send: make(chan []byte, 16)}
	GlobalHub.Register(client)
	t.Cleanup(func() { db.Pool, GlobalHub = originalPool, originalHub })

	background := time.Now().UTC().Add(-30 * time.Minute)
	stateBackground := "background"
	dropped := int64(65)
	id := uuid.New()
	open := CheckinRequest{
		AndroidUserState:       &stateBackground,
		UserSwitchDroppedCount: &dropped,
		UserSwitchEvents: []UserSwitchEvent{{
			ClientEventID: id.String(), BackgroundAt: background, Source: "broadcast",
		}},
	}
	firstReportAt := time.Now().UTC()
	first, err := persistUserSwitchData(context.Background(), deviceID, studentID, open, firstReportAt)
	if err != nil {
		t.Fatalf("initial user-switch report failed: %v", err)
	}
	if first.AlertID == nil || database.alertCount != 1 || database.dropped != dropped {
		t.Fatalf("initial report did not create one alert and store overflow")
	}
	if got := len(drainUserSwitchMessages(client)); got != 2 {
		t.Fatalf("initial report emitted %d websocket messages, want alert plus summary", got)
	}

	retry, err := persistUserSwitchData(context.Background(), deviceID, studentID, open, firstReportAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if retry.AlertID != nil || retry.Ack.AcceptedDroppedCount != dropped || database.alertCount != 1 || database.dropped != dropped {
		t.Fatalf("retry was not idempotent: alert=%v accepted=%d alerts=%d dropped=%d", retry.AlertID, retry.Ack.AcceptedDroppedCount, database.alertCount, database.dropped)
	}
	if got := len(drainUserSwitchMessages(client)); got != 0 {
		t.Fatalf("retry rebroadcast %d websocket messages", got)
	}
	if !database.lastReported.Equal(firstReportAt.Add(time.Minute)) {
		t.Fatalf("duplicate valid payload did not refresh last_reported_at")
	}

	// Manual teacher resolution followed by the return of the same interval
	// must not create a second alert.
	database.alertOpen = false
	stateForeground := "foreground"
	returned := background.Add(10 * time.Minute)
	duration := int64(10 * time.Minute / time.Millisecond)
	closeReport := CheckinRequest{
		AndroidUserState: &stateForeground,
		UserSwitchEvents: []UserSwitchEvent{{
			ClientEventID: id.String(), BackgroundAt: background, ReturnedAt: &returned,
			DurationMS: &duration, Source: "broadcast",
		}},
	}
	closed, err := persistUserSwitchData(context.Background(), deviceID, studentID, closeReport, time.Now().UTC())
	if err != nil {
		t.Fatalf("return report failed: %v", err)
	}
	if closed.AlertID != nil || database.alertCount != 1 {
		t.Fatalf("closing an existing interval created a new alert")
	}
	_ = drainUserSwitchMessages(client)

	nextDropped := int64(2)
	next := CheckinRequest{UserSwitchDroppedCount: &nextDropped, UserSwitchEvents: []UserSwitchEvent{{
		ClientEventID: uuid.NewString(), BackgroundAt: returned.Add(time.Minute), Source: "state_check",
	}}}
	nextResult, err := persistUserSwitchData(context.Background(), deviceID, studentID, next, time.Now().UTC())
	if err != nil {
		t.Fatalf("later distinct switch failed: %v", err)
	}
	if nextResult.AlertID == nil || database.alertCount != 2 || database.dropped != dropped+nextDropped || nextResult.Ack.AcceptedDroppedCount != nextDropped {
		t.Fatalf("later distinct switch did not create a fresh alert")
	}
	retryNext, err := persistUserSwitchData(context.Background(), deviceID, studentID, next, time.Now().UTC())
	if err != nil || retryNext.Ack.AcceptedDroppedCount != nextDropped || database.dropped != dropped+nextDropped {
		t.Fatalf("later retry changed overflow accounting: accepted=%d err=%v dropped=%d", retryNext.Ack.AcceptedDroppedCount, err, database.dropped)
	}
}

func TestTeacherUserSwitchesHandlesNullStateAndRetainsOldOpenInterval(t *testing.T) {
	deviceID, studentID, teacherID := uuid.New(), uuid.New(), uuid.New()
	database := newUserSwitchTestDB(deviceID, studentID, teacherID)
	old := time.Now().UTC().Add(-31 * 24 * time.Hour)
	database.events[uuid.New()] = &testUserSwitchEvent{backgroundAt: old, source: "broadcast"}
	database.state = nil
	originalPool := db.Pool
	db.Pool = database
	t.Cleanup(func() { db.Pool = originalPool })

	request := httptest.NewRequest(http.MethodGet, "/api/teacher/devices/"+deviceID.String()+"/user-switches", nil)
	routeContext := chi.NewRouteContext()
	routeContext.URLParams.Add("id", deviceID.String())
	request = request.WithContext(context.WithValue(context.WithValue(request.Context(), chi.RouteCtxKey, routeContext), ctxTeacherKey{}, teacherCtx{ID: teacherID, Role: "dev"}))
	response := httptest.NewRecorder()
	HandleTeacherGetUserSwitches(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET failed with %d: %s", response.Code, response.Body.String())
	}
	var envelope struct {
		Data struct {
			State  *string                  `json:"android_user_state"`
			Events []userSwitchHistoryEvent `json:"events"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.State != nil || len(envelope.Data.Events) != 1 {
		t.Fatalf("nullable state/old open interval was not preserved: state=%v events=%d", envelope.Data.State, len(envelope.Data.Events))
	}

	database.rowsErr = errors.New("rows failed")
	response = httptest.NewRecorder()
	HandleTeacherGetUserSwitches(response, request)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("rows.Err was not surfaced: got %d", response.Code)
	}
}

func TestTeacherUserSwitchesOwnership(t *testing.T) {
	deviceID, studentID, teacherID := uuid.New(), uuid.New(), uuid.New()
	database := newUserSwitchTestDB(deviceID, studentID, teacherID)
	old := db.Pool
	db.Pool = database
	t.Cleanup(func() { db.Pool = old })

	request := func(id uuid.UUID) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/api/teacher/devices/"+deviceID.String()+"/user-switches", nil)
		routeContext := chi.NewRouteContext()
		routeContext.URLParams.Add("id", deviceID.String())
		return req.WithContext(context.WithValue(context.WithValue(req.Context(), chi.RouteCtxKey, routeContext), ctxTeacherKey{}, teacherCtx{ID: id, Role: "teacher"}))
	}

	owned := httptest.NewRecorder()
	HandleTeacherGetUserSwitches(owned, request(teacherID))
	if owned.Code != http.StatusOK {
		t.Fatalf("owning teacher got %d: %s", owned.Code, owned.Body.String())
	}

	other := httptest.NewRecorder()
	HandleTeacherGetUserSwitches(other, request(uuid.New()))
	if other.Code != http.StatusForbidden {
		t.Fatalf("different teacher got %d, want 403", other.Code)
	}

	database.deviceExists = false
	missing := httptest.NewRecorder()
	HandleTeacherGetUserSwitches(missing, request(teacherID))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing device got %d, want 404", missing.Code)
	}
}

func TestCleanupUserSwitchesPreservesSummaryWhenAnyEventRemains(t *testing.T) {
	database := newUserSwitchTestDB(uuid.New(), uuid.New(), uuid.New())
	database.events[uuid.New()] = &testUserSwitchEvent{backgroundAt: time.Now().UTC().Add(-time.Hour), source: "broadcast"}
	old := db.Pool
	db.Pool = database
	t.Cleanup(func() { db.Pool = old })
	if err := CleanupUserSwitchEvents(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
	if database.cleanupUpdateSQL == "" || !strings.Contains(database.cleanupUpdateSQL, "NOT EXISTS") {
		t.Fatalf("cleanup did not guard summary clearing on retained events")
	}
	if database.cleanupDeleteSQL == "" {
		t.Fatalf("cleanup did not issue the stale-event DELETE")
	}
	for name, sql := range map[string]string{
		"delete": database.cleanupDeleteSQL,
		"update": database.cleanupUpdateSQL,
	} {
		if !strings.Contains(sql, "$1::timestamptz - INTERVAL '30 days'") {
			t.Fatalf("cleanup %s query must cast the cutoff parameter as timestamptz: %s", name, sql)
		}
		if strings.Contains(sql, "< $1 - INTERVAL '30 days'") {
			t.Fatalf("cleanup %s query still uses the ambiguous uncast cutoff: %s", name, sql)
		}
	}
}

func ptr[T any](value T) *T { return &value }

func drainUserSwitchMessages(client *Client) [][]byte {
	var messages [][]byte
	for {
		select {
		case message := <-client.send:
			messages = append(messages, message)
		default:
			return messages
		}
	}
}

type testUserSwitchEvent struct {
	backgroundAt time.Time
	returnedAt   *time.Time
	durationMS   *int64
	source       string
	lastReported time.Time
}

type userSwitchTestDB struct {
	deviceID, studentID, teacherID uuid.UUID
	state                          *string
	dropped                        int64
	lastSwitch, lastReturn         *time.Time
	firstReported, lastReported    time.Time
	events                         map[uuid.UUID]*testUserSwitchEvent
	deviceExists                   bool
	alertOpen                      bool
	rowsErr                        error
	alertCount                     int
	cleanupUpdateSQL               string
	cleanupDeleteSQL               string
}

func newUserSwitchTestDB(deviceID, studentID, teacherID uuid.UUID) *userSwitchTestDB {
	return &userSwitchTestDB{deviceID: deviceID, studentID: studentID, teacherID: teacherID, events: make(map[uuid.UUID]*testUserSwitchEvent), deviceExists: true}
}

func (d *userSwitchTestDB) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	if strings.HasPrefix(sql, "DELETE FROM android_user_switch_events") {
		d.cleanupDeleteSQL = sql
	}
	if strings.Contains(sql, "UPDATE devices d") {
		d.cleanupUpdateSQL = sql
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (d *userSwitchTestDB) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	if strings.Contains(sql, "SELECT client_event_id") {
		rows := make([]*testUserSwitchEvent, 0, len(d.events))
		for _, event := range d.events {
			rows = append(rows, event)
		}
		return &userSwitchRows{events: rows, err: d.rowsErr}, nil
	}
	return &userSwitchRows{}, nil
}

func (d *userSwitchTestDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	switch {
	case strings.Contains(sql, "FROM devices WHERE id = $1 FOR UPDATE"):
		return testRow(func(dest ...any) error {
			return assignTestValues(dest, d.state, d.lastSwitch, d.lastReturn, ptr(d.lastReported), ptr(d.dropped))
		})
	case strings.Contains(sql, "SELECT background_at, returned_at, duration_ms, source"):
		id := args[1].(uuid.UUID)
		event, ok := d.events[id]
		if !ok {
			return testRow(func(...any) error { return pgx.ErrNoRows })
		}
		return testRow(func(dest ...any) error {
			return assignTestValues(dest, event.backgroundAt, event.returnedAt, event.durationMS, event.source)
		})
	case strings.Contains(sql, "INSERT INTO android_user_switch_events"):
		id := args[1].(uuid.UUID)
		background := args[2].(time.Time)
		returned, _ := args[3].(*time.Time)
		duration, _ := args[4].(*int64)
		source := args[5].(string)
		reported := args[6].(time.Time)
		d.events[id] = &testUserSwitchEvent{backgroundAt: background, returnedAt: returned, durationMS: duration, source: source, lastReported: reported}
		if d.firstReported.IsZero() {
			d.firstReported = reported
		}
		d.lastReported = reported
		return testRow(func(dest ...any) error { return assignTestValues(dest, id) })
	case strings.Contains(sql, "UPDATE android_user_switch_events"):
		id := args[1].(uuid.UUID)
		event := d.events[id]
		if event.returnedAt == nil {
			event.returnedAt, _ = args[2].(*time.Time)
		}
		if event.durationMS == nil {
			event.durationMS, _ = args[3].(*int64)
		}
		event.lastReported = args[4].(time.Time)
		d.lastReported = event.lastReported
		return testRow(func(dest ...any) error { return assignTestValues(dest, id) })
	case strings.Contains(sql, "UPDATE devices") && strings.Contains(sql, "RETURNING android_user_state"):
		state, _ := args[1].(*string)
		if state != nil {
			d.state = state
		}
		if value, ok := args[2].(*time.Time); ok && value != nil {
			d.lastSwitch = value
		}
		if value, ok := args[3].(*time.Time); ok && value != nil {
			d.lastReturn = value
		}
		d.lastReported = args[4].(time.Time)
		d.dropped += args[5].(int64)
		return testRow(func(dest ...any) error {
			return assignTestValues(dest, d.state, d.lastSwitch, d.lastReturn, ptr(d.lastReported), ptr(d.dropped))
		})
	case strings.Contains(sql, "SELECT android_user_state"):
		return testRow(func(dest ...any) error {
			return assignTestValues(dest, d.state, d.lastSwitch, d.lastReturn, ptr(d.lastReported), ptr(d.dropped), int64(len(d.events)))
		})
	case strings.Contains(sql, "SELECT count(*) FROM android_user_switch_events"):
		return testRow(func(dest ...any) error { return assignTestValues(dest, int64(len(d.events))) })
	case strings.Contains(sql, "INSERT INTO alerts"):
		if d.alertOpen {
			return testRow(func(...any) error { return pgx.ErrNoRows })
		}
		d.alertOpen = true
		d.alertCount++
		id := args[0].(uuid.UUID)
		return testRow(func(dest ...any) error { return assignTestValues(dest, id) })
	case strings.Contains(sql, "SELECT created_by FROM users"):
		return testRow(func(dest ...any) error { return assignTestValues(dest, d.teacherID) })
	case strings.Contains(sql, "SELECT u.created_by"):
		if !d.deviceExists {
			return testRow(func(...any) error { return pgx.ErrNoRows })
		}
		return testRow(func(dest ...any) error { return assignTestValues(dest, d.teacherID) })
	default:
		return testRow(func(...any) error { return nil })
	}
}

func (d *userSwitchTestDB) Ping(context.Context) error { return nil }
func (d *userSwitchTestDB) Close()                     {}

type testRow func(...any) error

func (r testRow) Scan(dest ...any) error { return r(dest...) }

func assignTestValues(dest []any, values ...any) error {
	for i, value := range values {
		if i >= len(dest) {
			break
		}
		switch target := dest[i].(type) {
		case *uuid.UUID:
			*target = value.(uuid.UUID)
		case *string:
			if value == nil {
				*target = ""
			} else {
				*target = value.(string)
			}
		case **string:
			if value == nil {
				*target = nil
			} else {
				var copy string
				switch typed := value.(type) {
				case string:
					copy = typed
				case *string:
					if typed == nil {
						*target = nil
						continue
					}
					copy = *typed
				default:
					return errors.New("unsupported test string value")
				}
				*target = &copy
			}
		case *time.Time:
			if value != nil {
				switch typed := value.(type) {
				case time.Time:
					*target = typed
				case *time.Time:
					if typed == nil {
						return errors.New("cannot scan null into time.Time")
					}
					*target = *typed
				default:
					return errors.New("unsupported test time value")
				}
			}
		case **time.Time:
			if value == nil {
				*target = nil
			} else {
				var copy time.Time
				switch typed := value.(type) {
				case time.Time:
					copy = typed
				case *time.Time:
					if typed == nil {
						*target = nil
						continue
					}
					copy = *typed
				default:
					return errors.New("unsupported test time value")
				}
				*target = &copy
			}
		case **int64:
			if value == nil {
				*target = nil
			} else {
				var copy int64
				switch typed := value.(type) {
				case int64:
					copy = typed
				case *int64:
					if typed == nil {
						*target = nil
						continue
					}
					copy = *typed
				default:
					return errors.New("unsupported test integer value")
				}
				*target = &copy
			}
		case *int64:
			switch typed := value.(type) {
			case int64:
				*target = typed
			case *int64:
				if typed == nil {
					*target = 0
					continue
				}
				*target = *typed
			default:
				return errors.New("unsupported test integer value")
			}
		default:
			return errors.New("unsupported test scan target")
		}
	}
	return nil
}

type userSwitchRows struct {
	events []*testUserSwitchEvent
	index  int
	err    error
}

func (r *userSwitchRows) Close()                                       {}
func (r *userSwitchRows) Err() error                                   { return r.err }
func (r *userSwitchRows) CommandTag() pgconn.CommandTag                { return pgconn.NewCommandTag("SELECT 0") }
func (r *userSwitchRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *userSwitchRows) Next() bool {
	if r.index >= len(r.events) {
		return false
	}
	r.index++
	return true
}
func (r *userSwitchRows) Scan(dest ...any) error {
	event := r.events[r.index-1]
	return assignTestValues(dest, uuid.New(), event.backgroundAt, event.returnedAt, event.durationMS, event.source)
}
func (r *userSwitchRows) Values() ([]any, error) { return nil, nil }
func (r *userSwitchRows) RawValues() [][]byte    { return nil }
func (r *userSwitchRows) Conn() *pgx.Conn        { return nil }
