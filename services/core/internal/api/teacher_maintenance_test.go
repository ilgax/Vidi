package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

// ── HandleTeacherGetMaintenance ───────────────────────────────────────────────

func TestGetMaintenance_NotSet(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherGetMaintenance(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"enabled":false`)
}

func TestGetMaintenance_True(t *testing.T) {
	raw, _ := json.Marshal(true)
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*json.RawMessage) = raw
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherGetMaintenance(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"enabled":true`)
}

func TestGetMaintenance_False(t *testing.T) {
	raw, _ := json.Marshal(false)
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*json.RawMessage) = raw
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherGetMaintenance(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"enabled":false`)
}

func TestGetMaintenance_TeacherForbidden(t *testing.T) {
	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherGetMaintenance(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

// ── HandleTeacherSetMaintenance ───────────────────────────────────────────────

func TestSetMaintenance_BadJSON(t *testing.T) {
	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{invalid`)),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherSetMaintenance(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestSetMaintenance_ExecError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "exec fail"}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"enabled":true}`)),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherSetMaintenance(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestSetMaintenance_Enable(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"enabled":true}`)),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherSetMaintenance(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"enabled":true`)
}

func TestSetMaintenance_TeacherForbidden(t *testing.T) {
	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"enabled":true}`)),
		teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherSetMaintenance(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestSetMaintenance_Disable(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"enabled":false}`)),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherSetMaintenance(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"enabled":false`)
}
