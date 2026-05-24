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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

func blockScanFn(id, createdBy uuid.UUID, domain string) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = id
		*dest[1].(*string) = domain
		*dest[2].(**uuid.UUID) = nil // student_id nullable
		*dest[3].(*uuid.UUID) = createdBy
		*dest[4].(*bool) = true
		*dest[5].(*time.Time) = time.Now()
		return nil
	}
}

// ── HandleTeacherListBlocks ───────────────────────────────────────────────────

func TestListBlocks_Dev_Empty(t *testing.T) {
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
	HandleTeacherListBlocks(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"data":[]`)
}

func TestListBlocks_Teacher_One(t *testing.T) {
	teacherID := uuid.New()
	blockID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				blockScanFn(blockID, teacherID, "instagram.com"),
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherListBlocks(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "instagram.com")
}

func TestListBlocks_WithStudentID(t *testing.T) {
	teacherID := uuid.New()
	blockID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{scanFns: []func(...any) error{
				func(dest ...any) error {
					*dest[0].(*uuid.UUID) = blockID
					*dest[1].(*string) = "tiktok.com"
					*dest[2].(**uuid.UUID) = &stuID
					*dest[3].(*uuid.UUID) = teacherID
					*dest[4].(*bool) = true
					*dest[5].(*time.Time) = time.Now()
					return nil
				},
			}}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodGet, "/", nil),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherListBlocks(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "tiktok.com")
}

func TestListBlocks_QueryError(t *testing.T) {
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
	HandleTeacherListBlocks(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestListBlocks_ScanError(t *testing.T) {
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
	HandleTeacherListBlocks(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

// ── HandleTeacherCreateBlock ──────────────────────────────────────────────────

func TestCreateBlock_BadJSON(t *testing.T) {
	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{invalid`)),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherCreateBlock(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCreateBlock_EmptyDomain(t *testing.T) {
	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"domain":""}`)),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherCreateBlock(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCreateBlock_StudentNotOwned(t *testing.T) {
	stuID := uuid.New()
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	body := `{"domain":"youtube.com","student_id":"` + stuID.String() + `"}`
	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherCreateBlock(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestCreateBlock_InsertError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "insert fail"}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"domain":"youtube.com"}`)),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherCreateBlock(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestCreateBlock_OK_Global(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"domain":"youtube.com"}`)),
		teacherCtx{ID: uuid.New(), Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherCreateBlock(rec, req)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "youtube.com")
}

func TestCreateBlock_OK_WithStudent(t *testing.T) {
	stuID := uuid.New()
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		// studentOwned check
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = teacherID
			return nil
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	body := `{"domain":"tiktok.com","student_id":"` + stuID.String() + `"}`
	req := withTeacher(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherCreateBlock(rec, req)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "tiktok.com")
}

// ── HandleTeacherDeleteBlock ──────────────────────────────────────────────────

func TestDeleteBlock_BadID(t *testing.T) {
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", "not-uuid"),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteBlock(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestDeleteBlock_NotFound(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", uuid.New().String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteBlock(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestDeleteBlock_Forbidden(t *testing.T) {
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New() // owned by someone else
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", uuid.New().String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteBlock(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestDeleteBlock_ExecError(t *testing.T) {
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = teacherID
			return nil
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "exec fail"}
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", uuid.New().String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteBlock(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestDeleteBlock_OK(t *testing.T) {
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = teacherID
			return nil
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("DELETE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", uuid.New().String()),
		teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherDeleteBlock(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestDeleteBlock_OK_Dev(t *testing.T) {
	someOtherTeacher := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = someOtherTeacher
			return nil
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("DELETE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodDelete, "/", nil), "id", uuid.New().String()),
		teacherCtx{ID: uuid.New(), Role: "dev"}) // dev can delete any block
	rec := httptest.NewRecorder()
	HandleTeacherDeleteBlock(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

// ── studentOwned ──────────────────────────────────────────────────────────────

func TestStudentOwned_Dev(t *testing.T) {
	t.Parallel()
	owns, err := studentOwned(context.Background(), &MockDB{}, uuid.New(), teacherCtx{Role: "dev"})
	assert.NoError(t, err)
	assert.True(t, owns)
}

func TestStudentOwned_TeacherOwns(t *testing.T) {
	t.Parallel()
	teacherID := uuid.New()
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = teacherID; return nil },
	}
	owns, err := studentOwned(context.Background(), mock, uuid.New(), teacherCtx{ID: teacherID, Role: "teacher"})
	assert.NoError(t, err)
	assert.True(t, owns)
}

func TestStudentOwned_TeacherNotOwns(t *testing.T) {
	t.Parallel()
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
	}
	owns, err := studentOwned(context.Background(), mock, uuid.New(), teacherCtx{ID: uuid.New(), Role: "teacher"})
	assert.NoError(t, err)
	assert.False(t, owns)
}

func TestStudentOwned_DBError(t *testing.T) {
	t.Parallel()
	mock := &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "db error"} },
	}
	owns, err := studentOwned(context.Background(), mock, uuid.New(), teacherCtx{Role: "teacher"})
	assert.Error(t, err)
	assert.False(t, owns)
}

// ── chi helper (already in teacher_devices_test.go, available package-wide)

var _ = chi.NewRouter // suppress unused import warning if any
