package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
)

func alertScanFn(id, deviceID uuid.UUID) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = id
		*dest[1].(*uuid.UUID) = deviceID
		*dest[2].(*string) = "vpn_suspected"
		*dest[3].(*int) = 5
		*dest[4].(*time.Time) = time.Now()
		*dest[5].(**time.Time) = nil
		*dest[6].(*bool) = false
		return nil
	}
}

// ── HandleTeacherListAlerts ───────────────────────────────────────────────────

func TestListAlerts_Dev_Empty(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListAlerts(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"data":[]`)
}

func TestListAlerts_Teacher_One(t *testing.T) {
	teacherID := uuid.New()
	alertID := uuid.New()
	devID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				alertScanFn(alertID, devID),
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherListAlerts(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), alertID.String())
}

func TestListAlerts_QueryError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return nil, &SimpleError{msg: "db error"}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListAlerts(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestListAlerts_ScanError(t *testing.T) {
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
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherListAlerts(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// ── HandleTeacherUpdateAlert ──────────────────────────────────────────────────

func TestUpdateAlert_BadID(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", "not-uuid"),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestUpdateAlert_BadJSON(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{invalid`)), "id", uuid.New().String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestUpdateAlert_AlertNotFound(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", uuid.New().String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestUpdateAlert_Forbidden(t *testing.T) {
	devID := uuid.New()
	teacherID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			// SELECT device_id FROM alerts
			func(dest ...any) error { *dest[0].(*uuid.UUID) = devID; return nil },
			// deviceOwned JOIN: returns different teacher
			func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", uuid.New().String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestUpdateAlert_OwnershipError(t *testing.T) {
	devID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error { *dest[0].(*uuid.UUID) = devID; return nil },
			func(_ ...any) error { return &SimpleError{msg: "db error"} },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", uuid.New().String()),
		teacherCtx{Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestUpdateAlert_UpdateError(t *testing.T) {
	devID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error { *dest[0].(*uuid.UUID) = devID; return nil },
			// UPDATE RETURNING fails
			func(_ ...any) error { return &SimpleError{msg: "update fail"} },
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{}`)), "id", uuid.New().String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestUpdateAlert_OK_Acknowledge(t *testing.T) {
	alertID := uuid.New()
	devID := uuid.New()
	teacherID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			// SELECT device_id
			func(dest ...any) error { *dest[0].(*uuid.UUID) = devID; return nil },
			// deviceOwned (teacher owns)
			func(dest ...any) error { *dest[0].(*uuid.UUID) = teacherID; return nil },
			// UPDATE RETURNING
			alertScanFn(alertID, devID),
		},
	}
	defer func() { db.Pool = old }()

	body := `{"acknowledged":true}`
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body)), "id", alertID.String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), alertID.String())
}

func TestUpdateAlert_OK_Dev(t *testing.T) {
	alertID := uuid.New()
	devID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error { *dest[0].(*uuid.UUID) = devID; return nil },
			// Dev: no ownership queryRow
			alertScanFn(alertID, devID),
		},
	}
	defer func() { db.Pool = old }()

	now := time.Now()
	body := `{"resolved_at":"` + now.Format(time.RFC3339) + `"}`
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body)), "id", alertID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

var _ = chi.NewRouter // suppress unused import
