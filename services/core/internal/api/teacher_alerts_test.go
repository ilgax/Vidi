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

var _ = chi.NewRouter // suppress unused import

func TestLegacyAlertMutationIsGone(t *testing.T) {
	rec := httptest.NewRecorder()
	HandleTeacherUpdateAlert(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"acknowledged":true}`)))
	assert.Equal(t, http.StatusGone, rec.Code)
}
