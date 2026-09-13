package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	"github.com/stretchr/testify/assert"
)

// ── helpers ───────────────────────────────────────────────────────────────────

// deviceScanFn fills every destination in deviceCols. By default the six
// Play Integrity columns scan as NULL (legacy/unverified device), matching
// the nullable migration design; integrityScanFn overrides them.
func deviceScanFn(id, studentID uuid.UUID) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = id
		*dest[1].(*uuid.UUID) = studentID
		*dest[2].(*string) = "udid-123"
		*dest[3].(*string) = "android"
		*dest[4].(**string) = nil     // name
		*dest[5].(**string) = nil     // model
		*dest[6].(**string) = nil     // os_version
		*dest[7].(**time.Time) = nil  // last_checkin (deprecated alias)
		*dest[8].(**time.Time) = nil  // last_management_checkin
		*dest[9].(**time.Time) = nil  // last_dns_at
		*dest[10].(**string) = nil    // last_ip
		*dest[11].(**string) = nil    // last_asn
		*dest[12].(**string) = nil    // last_ip_type
		*dest[13].(*int) = 20         // grace_period_mins (deprecated)
		*dest[14].(**time.Time) = nil // removed_at
		*dest[15].(*bool) = false     // unresolved vpn_suspected alert
		*dest[16].(*bool) = false     // dev_portal_blocked
		*dest[17].(**string) = nil    // push_token
		*dest[18].(**time.Time) = nil // locked_until
		*dest[19].(**string) = nil    // lock_message
		*dest[20].(**string) = nil    // lock_image_url
		*dest[21].(*int64) = 0        // lock_revision
		*dest[22].(*[]byte) = nil     // protection_health
		*dest[23].(**time.Time) = nil // protection_health_reported_at
		*dest[24].(*time.Time) = time.Now()
		*dest[25].(**string) = nil    // integrity_state
		*dest[26].(*[]byte) = nil     // integrity_verdict_json (JSONB)
		*dest[27].(**time.Time) = nil // integrity_last_attempted_at
		*dest[28].(**time.Time) = nil // integrity_last_success_at
		*dest[29].(**string) = nil    // integrity_last_error_category
		*dest[30].(**string) = nil    // integrity_last_error_message
		*dest[31].(**time.Time) = nil // dns_monitoring_resumed_at
		*dest[32].(**time.Time) = nil // last_private_relay_attempt_at
		return nil
	}
}

func TestScanDeviceSerializesIndependentStates(t *testing.T) {
	base := deviceScanFn(uuid.New(), uuid.New())
	oldManagement := time.Now().Add(-49 * time.Hour)
	recentDNS := time.Now().Add(-5 * time.Minute)
	scan := func(dest ...any) error {
		if err := base(dest...); err != nil {
			return err
		}
		*dest[8].(**time.Time) = &oldManagement
		*dest[9].(**time.Time) = &recentDNS
		*dest[15].(*bool) = true
		return nil
	}

	device, err := scanDevice(&MockRow{ScanFunc: scan})
	if err != nil {
		t.Fatalf("scanDevice returned an error: %v", err)
	}
	if device.EnrollmentStatus != "enrolled" || device.Status != "enrolled" {
		t.Fatalf("enrollment state = %q/%q, want enrolled", device.EnrollmentStatus, device.Status)
	}
	if device.ManagementStatus != managementStatusOffline {
		t.Fatalf("management status = %q, want offline", device.ManagementStatus)
	}
	if device.DNSStatus != dnsStatusActive {
		t.Fatalf("DNS status = %q, want active", device.DNSStatus)
	}
	if !device.VPNSuspected {
		t.Fatal("expected unresolved VPN alert to serialize as risk")
	}
	payload, err := json.Marshal(device)
	if err != nil {
		t.Fatalf("marshal device response: %v", err)
	}
	if strings.Contains(string(payload), `"status":"silent"`) || strings.Contains(string(payload), `"status":"vpn_suspected"`) {
		t.Fatalf("legacy status alias leaked a health/risk state: %s", payload)
	}
	if !strings.Contains(string(payload), `"last_private_relay_attempt_at":null`) {
		t.Fatalf("device API must serialize no Private Relay attempt as null: %s", payload)
	}
}

func TestScanDeviceSerializesPrivateRelayAttemptTimestamp(t *testing.T) {
	attemptedAt := time.Date(2026, 8, 13, 10, 30, 0, 0, time.UTC)
	base := deviceScanFn(uuid.New(), uuid.New())
	scan := func(dest ...any) error {
		if err := base(dest...); err != nil {
			return err
		}
		*dest[3].(*string) = "ios"
		*dest[32].(**time.Time) = &attemptedAt
		return nil
	}

	device, err := scanDevice(&MockRow{ScanFunc: scan})
	if err != nil {
		t.Fatalf("scanDevice returned an error: %v", err)
	}
	if device.LastPrivateRelayAttemptAt == nil || !device.LastPrivateRelayAttemptAt.Equal(attemptedAt) {
		t.Fatalf("private relay attempt = %v, want %s", device.LastPrivateRelayAttemptAt, attemptedAt)
	}
	payload, err := json.Marshal(device)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `"last_private_relay_attempt_at":"2026-08-13T10:30:00Z"`) {
		t.Fatalf("device API omitted private relay attempt timestamp: %s", payload)
	}
}

// integrityScanFn overrides the six nullable integrity destinations with the
// given values. Pass nil to keep a column NULL.
type integrityScanValues struct {
	state             *string
	verdictJSON       []byte
	lastAttemptedAt   *time.Time
	lastSuccessAt     *time.Time
	lastErrorCategory *string
	lastErrorMessage  *string
}

func withIntegrity(base func(...any) error, v integrityScanValues) func(...any) error {
	return func(dest ...any) error {
		if err := base(dest...); err != nil {
			return err
		}
		if v.state != nil {
			*dest[25].(**string) = v.state
		}
		if v.verdictJSON != nil {
			*dest[26].(*[]byte) = v.verdictJSON
		}
		if v.lastAttemptedAt != nil {
			*dest[27].(**time.Time) = v.lastAttemptedAt
		}
		if v.lastSuccessAt != nil {
			*dest[28].(**time.Time) = v.lastSuccessAt
		}
		if v.lastErrorCategory != nil {
			*dest[29].(**string) = v.lastErrorCategory
		}
		if v.lastErrorMessage != nil {
			*dest[30].(**string) = v.lastErrorMessage
		}
		return nil
	}
}

func lockRevisionScanFn(revision int64) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*int64) = revision
		return nil
	}
}

func allowAndroidCommands(t *testing.T) {
	t.Helper()
	oldSend := sendAndroidCommand
	oldReady := firebaseCommandReady
	sendAndroidCommand = func(context.Context, string, map[string]string) error {
		return nil
	}
	firebaseCommandReady = func() bool { return true }
	t.Cleanup(func() {
		sendAndroidCommand = oldSend
		firebaseCommandReady = oldReady
	})
}

func chiCtxWithID(r *http.Request, key, val string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(key, val)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

// ── HandleTeacherListDevices ──────────────────────────────────────────────────

func TestListDevices_Dev_Empty(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"data":[]`)
}

func TestListDevices_Teacher_One(t *testing.T) {
	teacherID := uuid.New()
	devID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				deviceScanFn(devID, stuID),
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), devID.String())
}

func TestListDevices_QueryError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return nil, &SimpleError{msg: "db down"}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestListDevices_ScanError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				func(_ ...any) error { return &SimpleError{msg: "scan fail"} },
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

type interruptedDeviceRows struct{ *FuncRows }

func (*interruptedDeviceRows) Err() error { return &SimpleError{msg: "device stream interrupted"} }

func TestListDevices_InterruptedStreamDoesNotReturnPartialSuccess(t *testing.T) {
	device := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &interruptedDeviceRows{&FuncRows{scanFns: []func(...any) error{deviceScanFn(device, uuid.New())}}}, nil
		},
	}
	defer func() { db.Pool = old }()
	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil), teacherCtx{ID: uuid.New(), Role: "teacher"})
	response := httptest.NewRecorder()
	HandleTeacherListDevices(response, req)
	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.NotContains(t, response.Body.String(), device.String())
}

func TestListDevices_AllIntegrityFieldsNULL_ScansAndReturns200(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				deviceScanFn(devID, stuID), // every integrity destination is NULL
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	// NULL integrity rows must not produce a populated Integrity object.
	assert.Contains(t, rec.Body.String(), `"integrity":null`)
	assert.Contains(t, rec.Body.String(), devID.String())
}

func TestListDevices_AllIntegrityFieldsNULL_DevicelessLegacyDevice(t *testing.T) {
	// iOS device pre-Integrity: every integrity column NULL, response 200,
	// no panic, no populated Integrity object.
	devID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				func(dest ...any) error {
					if err := deviceScanFn(devID, stuID)(dest...); err != nil {
						return err
					}
					*dest[3].(*string) = "ios"
					return nil
				},
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"platform":"ios"`)
	assert.Contains(t, rec.Body.String(), `"integrity":null`)
}

func TestListDevices_PartialIntegrityData_DoesNotFail(t *testing.T) {
	// Only integrity_state set; the remaining five columns NULL. Must not
	// panic or fail the scan; the Integrity object shows the state only.
	devID := uuid.New()
	stuID := uuid.New()
	attempted := time.Date(2026, 8, 8, 12, 0, 0, 0, time.UTC)
	state := "unavailable"

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				withIntegrity(deviceScanFn(devID, stuID), integrityScanValues{
					state:           &state,
					lastAttemptedAt: &attempted,
				}),
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"state":"unavailable"`)
	assert.Contains(t, rec.Body.String(), `"last_attempted_at"`)
	assert.NotContains(t, rec.Body.String(), `"last_success_at"`)
	assert.NotContains(t, rec.Body.String(), "0001-01-01")
}

func TestListDevices_PopulatedIntegrityData_ReturnsExpectedResponse(t *testing.T) {
	// Fully populated Android integrity row: state, verdicts, version,
	// timestamps, and error details all serialize.
	devID := uuid.New()
	stuID := uuid.New()
	state := "trusted"
	attempted := time.Date(2026, 8, 8, 12, 0, 0, 0, time.UTC)
	succeeded := time.Date(2026, 8, 8, 12, 0, 5, 0, time.UTC)
	verdictJSON := []byte(`{"app_recognition_verdict":"PLAY_RECOGNIZED","device_integrity_verdicts":["MEETS_DEVICE_INTEGRITY","MEETS_BASIC_INTEGRITY"],"version_code":1100}`)
	category := "none"
	message := ""

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				withIntegrity(deviceScanFn(devID, stuID), integrityScanValues{
					state:             &state,
					verdictJSON:       verdictJSON,
					lastAttemptedAt:   &attempted,
					lastSuccessAt:     &succeeded,
					lastErrorCategory: &category,
					lastErrorMessage:  &message,
				}),
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListDevices(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, `"state":"trusted"`)
	assert.Contains(t, body, `"app_recognition_verdict":"PLAY_RECOGNIZED"`)
	assert.Contains(t, body, `"device_integrity_verdicts":["MEETS_DEVICE_INTEGRITY","MEETS_BASIC_INTEGRITY"]`)
	assert.Contains(t, body, `"version_code":1100`)
	assert.Contains(t, body, `"last_success_at":"2026-08-08T12:00:05Z"`)
	assert.Contains(t, body, `"last_error_category":"none"`)
}

// ── HandleTeacherGetDevice ────────────────────────────────────────────────────

func TestGetDevice_BadID(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodGet, "/", nil), "id", "not-a-uuid"),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherGetDevice(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestGetDevice_NotFound(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodGet, "/", nil), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherGetDevice(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGetDevice_Forbidden(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	teacherID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			deviceScanFn(devID, stuID),
			// ownership: createdBy is some other teacher
			func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodGet, "/", nil), "id", devID.String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherGetDevice(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestGetDevice_OK_Dev(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: deviceScanFn(devID, stuID),
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodGet, "/", nil), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherGetDevice(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), devID.String())
	// Independent signals must be present: management and DNS are derived
	// from separate timestamps and serialize alongside enrollment state.
	assert.Contains(t, rec.Body.String(), `"management_status"`)
	assert.Contains(t, rec.Body.String(), `"dns_status"`)
	assert.Contains(t, rec.Body.String(), `"last_management_checkin"`)
	assert.Contains(t, rec.Body.String(), `"last_dns_at"`)
}

func TestGetDevice_OwnershipDBError(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			deviceScanFn(devID, stuID),
			func(_ ...any) error { return &SimpleError{msg: "ownership db error"} },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodGet, "/", nil), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherGetDevice(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

// ── HandleTeacherUpdateDevice ─────────────────────────────────────────────────

func TestUpdateDevice_BadID(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", "bad"),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestUpdateDevice_BadJSON(t *testing.T) {
	devID := uuid.New()
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{invalid`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestUpdateDevice_OwnershipNotFound(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "not found"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestUpdateDevice_Forbidden(t *testing.T) {
	devID := uuid.New()
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestUpdateDevice_ExecError(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "exec fail"}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// Only a dev-role account may change dev-portal blocking for a device.
func TestUpdateDevice_DevPortalBlock_TeacherForbidden(t *testing.T) {
	devID := uuid.New()
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"dev_portal_blocked":true}`)), "id", devID.String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

// A dev who blocks the portal also revokes any active dev mode immediately.
func TestUpdateDevice_DevPortalBlock_DevRevokesDevMode(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	old := db.Pool
	execSQLs := []string{}
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQLs = append(execSQLs, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: deviceScanFn(devID, stuID),
	}
	defer func() { db.Pool = old }()

	// Put the device in dev mode first.
	SetDevMode(devID, true)
	defer SetDevMode(devID, false)

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"dev_portal_blocked":true}`)), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	if IsDevMode(devID) {
		t.Fatal("blocking dev portal must revoke active dev mode")
	}
}

func TestUpdateDevice_OK(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		// 1. ownership (dev: no queryRow for this)
		// 1. Exec UPDATE succeeds
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		// 2. SELECT after update
		queryRowScanFn: deviceScanFn(devID, stuID),
	}
	defer func() { db.Pool = old }()

	name := "New Name"
	body := `{"name":"New Name"}`
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body)), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	_ = name
}

func TestUpdateDevice_RefetchError(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "refetch fail"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateDevice(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// ── HandleTeacherDeleteDevice ─────────────────────────────────────────────────

func TestDeleteDevice_BadID(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", "bad"),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteDevice(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestDeleteDevice_NotFound(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", devID.String()),
		teacherCtx{Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteDevice(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestDeleteDevice_Forbidden(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteDevice(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestDeleteDevice_ExecError(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, query string, _ ...any) pgx.Row {
			if strings.HasPrefix(query, "UPDATE devices") {
				return &MockRow{ScanFunc: func(...any) error { return &SimpleError{msg: "update fail"} }}
			}
			return &MockRow{ScanFunc: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil }}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "exec fail"}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteDevice(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// ── HandleTeacherLockDevice ───────────────────────────────────────────────────

func TestLockDevice_BadID(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", "bad"),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestLockDevice_NotFound(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestLockDevice_Forbidden(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestLockDevice_ExecError(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "udid"
				*dest[1].(*string) = "ios"
				*dest[2].(**string) = nil
				return nil
			},
			func(_ ...any) error { return &SimpleError{msg: "exec fail"} },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestLockDevice_ReadDeviceError(t *testing.T) {
	devID := uuid.New()
	execCalled := 0
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCalled++
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestLockDevice_OK_Indefinite(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	token := "android-token"
	allowAndroidCommands(t)
	execCount := 0
	rowCount := 0
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			// SELECT udid, platform, push_token
			func(dest ...any) error {
				rowCount++
				*dest[0].(*string) = "udid-x"
				*dest[1].(*string) = "android"
				*dest[2].(**string) = &token
				return nil
			},
			lockRevisionScanFn(1),
			// SELECT final device
			deviceScanFn(devID, stuID),
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestLockDevice_OK_WithDuration(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// iOS lock now enqueues via PUT /v1/enqueue/{udid} with an XML
		// DeviceLock command plist as the body.
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		if r.URL.Path != "/v1/enqueue/udid-y" {
			t.Errorf("expected enqueue path /v1/enqueue/udid-y, got %s", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(body, []byte("<string>DeviceLock</string>")) {
			t.Errorf("DeviceLock plist body missing RequestType DeviceLock: %s", body)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	oldMDMURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	t.Cleanup(func() { nanomdmApiUrl = oldMDMURL })
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT udid, platform, push_token"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "udid-y"
					*dest[1].(*string) = "ios"
					*dest[2].(**string) = nil
					return nil
				}}
			case strings.Contains(sql, "SELECT EXISTS"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			case strings.Contains(sql, "RETURNING lock_revision"):
				return &MockRow{ScanFunc: lockRevisionScanFn(1)}
			default:
				return &MockRow{ScanFunc: deviceScanFn(devID, stuID)}
			}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"duration_mins":30}`)), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	// iOS enqueue stores the command for the device's next check-in but does
	// not confirm delivery (APNs push), so the teacher sees pending state.
	assert.Equal(t, http.StatusAccepted, rec.Code)
	assert.Contains(t, rec.Body.String(), `"command_delivery":"pending_reconciliation"`)
}

func TestLockDevice_AndroidWithoutPushToken(t *testing.T) {
	devID := uuid.New()
	execCalled := false
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCalled = true
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = "android-udid"
			*dest[1].(*string) = "android"
			*dest[2].(**string) = nil
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "has not registered a Firebase push token")
	assert.False(t, execCalled)
}

func TestLockDevice_V120FirebaseUnavailableDoesNotMutateState(t *testing.T) {
	devID := uuid.New()
	token := "android-token"
	queryCalls := 0
	oldReady := firebaseCommandReady
	firebaseCommandReady = func() bool { return false }
	t.Cleanup(func() { firebaseCommandReady = oldReady })

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			queryCalls++
			if queryCalls > 1 {
				t.Fatal("lock state mutated while Firebase was unavailable")
			}
			*dest[0].(*string) = "android-udid"
			*dest[1].(*string) = "android"
			*dest[2].(**string) = &token
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "Firebase messaging is unavailable")
	assert.Equal(t, 1, queryCalls)
}

func TestLockDevice_FirebaseDeliveryErrorIsVisible(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	token := "android-token"
	oldSend := sendAndroidCommand
	oldReady := firebaseCommandReady
	sendAndroidCommand = func(context.Context, string, map[string]string) error {
		return &SimpleError{msg: "firebase rejected command"}
	}
	firebaseCommandReady = func() bool { return true }
	t.Cleanup(func() {
		sendAndroidCommand = oldSend
		firebaseCommandReady = oldReady
	})

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "android-udid"
				*dest[1].(*string) = "android"
				*dest[2].(**string) = &token
				return nil
			},
			lockRevisionScanFn(1),
			deviceScanFn(devID, stuID),
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)

	assert.Equal(t, http.StatusAccepted, rec.Code)
}

func TestLockDevice_RefetchError(t *testing.T) {
	devID := uuid.New()
	token := "android-token"
	allowAndroidCommands(t)
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "udid"
				*dest[1].(*string) = "android"
				*dest[2].(**string) = &token
				return nil
			},
			lockRevisionScanFn(1),
			func(_ ...any) error { return &SimpleError{msg: "refetch fail"} },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherLockDevice(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// ── HandleTeacherUnlockDevice ─────────────────────────────────────────────────

func TestUnlockDevice_BadID(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", "bad"),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestUnlockDevice_NotFound(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestUnlockDevice_Forbidden(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestUnlockDevice_ExecError(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "ios"
				*dest[1].(**string) = nil
				return nil
			},
			func(_ ...any) error { return &SimpleError{msg: "exec fail"} },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestUnlockDevice_OK(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			// platform and push_token query
			func(dest ...any) error {
				*dest[0].(*string) = "ios"
				*dest[1].(**string) = nil
				return nil
			},
			lockRevisionScanFn(1),
			// final device fetch
			deviceScanFn(devID, stuID),
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestUnlockDevice_AndroidWithoutPushToken(t *testing.T) {
	devID := uuid.New()
	execCalled := false
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCalled = true
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = "android"
			*dest[1].(**string) = nil
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.False(t, execCalled)
}

func TestUnlockDevice_V120FirebaseUnavailableDoesNotMutateState(t *testing.T) {
	devID := uuid.New()
	token := "android-token"
	queryCalls := 0
	oldReady := firebaseCommandReady
	firebaseCommandReady = func() bool { return false }
	t.Cleanup(func() { firebaseCommandReady = oldReady })

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			queryCalls++
			if queryCalls > 1 {
				t.Fatal("unlock state mutated while Firebase was unavailable")
			}
			*dest[0].(*string) = "android"
			*dest[1].(**string) = &token
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, 1, queryCalls)
}

func TestUnlockDevice_FirebaseDeliveryErrorIsVisible(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	token := "android-token"
	oldSend := sendAndroidCommand
	oldReady := firebaseCommandReady
	sendAndroidCommand = func(context.Context, string, map[string]string) error {
		return &SimpleError{msg: "firebase rejected command"}
	}
	firebaseCommandReady = func() bool { return true }
	t.Cleanup(func() {
		sendAndroidCommand = oldSend
		firebaseCommandReady = oldReady
	})

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "android"
				*dest[1].(**string) = &token
				return nil
			},
			lockRevisionScanFn(2),
			deviceScanFn(devID, stuID),
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)

	assert.Equal(t, http.StatusAccepted, rec.Code)
}

func TestUnlockDevice_RefetchError(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "ios"
				*dest[1].(**string) = nil
				return nil
			},
			lockRevisionScanFn(1),
			func(_ ...any) error { return &SimpleError{msg: "refetch fail"} },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// ── sendDeviceLockCommand ─────────────────────────────────────────────────────

func TestSendDeviceLockCommand_UnknownPlatform(t *testing.T) {
	t.Parallel()
	// Should not panic for unknown platform.
	assert.NoError(t, sendDeviceLockCommand(context.Background(), uuid.Nil, "udid", "unknown", nil, time.Now(), nil, nil, 1))
}

func TestSendDeviceLockCommand_Android_NilToken(t *testing.T) {
	t.Parallel()
	assert.Error(t, sendDeviceLockCommand(context.Background(), uuid.Nil, "udid", "android", nil, time.Now(), nil, nil, 1))
}

func TestSendDeviceLockCommand_Android_ContentFreeNudge(t *testing.T) {
	token := "fcm-token-abc"
	message := "Focus on the lesson"
	imageURL := "https://example.test/lock.png"
	lockedUntil := time.Now().UTC().Add(30 * time.Minute)
	oldSend := sendAndroidCommand
	sendAndroidCommand = func(_ context.Context, gotToken string, payload map[string]string) error {
		assert.Equal(t, token, gotToken)
		// Content-free nudge contract: FCM never carries lock state.
		assert.Equal(t, "checkin", payload["action"])
		assert.Empty(t, payload["until"])
		assert.Empty(t, payload["revision"])
		assert.Empty(t, payload["message"])
		assert.Empty(t, payload["image_url"])
		return nil
	}
	t.Cleanup(func() { sendAndroidCommand = oldSend })

	assert.NoError(
		t,
		sendDeviceLockCommand(
			context.Background(),
			uuid.Nil,
			"udid",
			"android",
			&token,
			lockedUntil,
			&message,
			&imageURL,
			7,
		),
	)
}

func TestSendDeviceLockCommand_iOS_OK(t *testing.T) {
	// Stand up a fake NanoMDM endpoint asserting the NanoMDM v0.9.0
	// enqueue contract: PUT /v1/enqueue/{udid} with an XML DeviceLock
	// command plist body.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT to /v1/enqueue, got %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/v1/enqueue/udid-ios" {
			t.Errorf("unexpected enqueue path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"<string>DeviceLock</string>",
			"<key>Command</key>",
			"<key>CommandUUID</key>",
		} {
			if !bytes.Contains(body, []byte(want)) {
				t.Errorf("DeviceLock plist body missing %q: %s", want, body)
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Point nanomdmApiUrl at our fake server.
	old := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	defer func() { nanomdmApiUrl = old }()
	oldPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{}
		},
	}
	defer func() { db.Pool = oldPool }()

	err := sendDeviceLockCommand(context.Background(), uuid.New(), "udid-ios", "ios", nil, time.Now(), nil, nil, 1)
	if err != nil {
		t.Errorf("iOS DeviceLock enqueue failed: %v", err)
	}
}

func TestSendDeviceLockCommand_iOS_RequestBuildError(t *testing.T) {
	// Inject a failing newHTTPRequest to cover the err!=nil early-return branch.
	old := newHTTPRequest
	newHTTPRequest = func(_ context.Context, _, _ string, _ io.Reader) (*http.Request, error) {
		return nil, &SimpleError{msg: "injected build error"}
	}
	defer func() { newHTTPRequest = old }()

	assert.Error(t, sendDeviceLockCommand(context.Background(), uuid.Nil, "udid", "ios", nil, time.Now(), nil, nil, 1))
}

func TestSendDeviceLockCommand_iOS_HTTPError(t *testing.T) {
	// Use a closed server to force connection refused.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // immediately close so requests fail

	old := nanomdmApiUrl
	nanomdmApiUrl = url
	defer func() { nanomdmApiUrl = old }()

	assert.Error(t, sendDeviceLockCommand(context.Background(), uuid.Nil, "udid-ios", "ios", nil, time.Now(), nil, nil, 1))
}

func TestSendDeviceLockCommand_iOS_HTTPStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	old := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	t.Cleanup(func() { nanomdmApiUrl = old })

	assert.Error(t, sendDeviceLockCommand(context.Background(), uuid.Nil, "udid-ios", "ios", nil, time.Now(), nil, nil, 1))
}

func TestSendDeviceLockCommand_iOS_WithAPIKey(t *testing.T) {
	// Cover the nanomdmApiKey != "" branch that sets BasicAuth and the
	// NanoMDM enqueue contract (PUT + XML DeviceLock plist body).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "nanomdm" || pass != "test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/enqueue/") {
			t.Errorf("unexpected enqueue path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if !bytes.Contains(body, []byte("<string>DeviceLock</string>")) {
			t.Errorf("DeviceLock plist body missing RequestType: %s", body)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	oldURL := nanomdmApiUrl
	oldKey := nanomdmApiKey
	oldPool := db.Pool
	nanomdmApiUrl = srv.URL
	nanomdmApiKey = "test-key"
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{}
		},
	}
	defer func() {
		nanomdmApiUrl = oldURL
		nanomdmApiKey = oldKey
		db.Pool = oldPool
	}()

	_ = sendDeviceLockCommand(context.Background(), uuid.New(), "udid-ios-key", "ios", nil, time.Now(), nil, nil, 1)
}

func TestUnlockDevice_WithPushToken(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	token := "push-tok-xyz"
	allowAndroidCommands(t)

	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			// platform and push_token query
			func(dest ...any) error {
				*dest[0].(*string) = "android"
				*dest[1].(**string) = &token
				return nil
			},
			lockRevisionScanFn(1),
			// final device fetch
			deviceScanFn(devID, stuID),
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", devID.String()),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUnlockDevice(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}
