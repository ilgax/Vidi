package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

func TestEnroll_BadJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll", strings.NewReader(`{bad`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestEnroll_MissingFields(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":""}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestEnroll_TokenNotFound(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "no rows"} },
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"bad-token","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestEnroll_TokenAlreadyUsed(t *testing.T) {
	used := time.Now()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New()
			*dest[1].(**time.Time) = &used // used_at non-nil → already used
			*dest[2].(*time.Time) = time.Now().Add(time.Hour)
			*dest[3].(**uuid.UUID) = nil
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "already been used")
}

func TestEnroll_TokenExpired(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New()
			*dest[1].(**time.Time) = nil
			*dest[2].(*time.Time) = time.Now().Add(-time.Hour) // expired
			*dest[3].(**uuid.UUID) = nil
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusGone, rec.Code)
}

func TestEnroll_UDIDCheckError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New()
				*dest[1].(**time.Time) = nil
				*dest[2].(*time.Time) = time.Now().Add(time.Hour)
				*dest[3].(**uuid.UUID) = nil
				return nil
			},
			func(_ ...any) error { return &SimpleError{msg: "db error"} },
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestEnroll_UDIDAlreadyEnrolled(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New()
				*dest[1].(**time.Time) = nil
				*dest[2].(*time.Time) = time.Now().Add(time.Hour)
				*dest[3].(**uuid.UUID) = nil
				return nil
			},
			func(dest ...any) error {
				*dest[0].(*bool) = true // udid exists
				return nil
			},
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code)
}

func TestEnroll_InsertDeviceError(t *testing.T) {
	execCount := 0
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New()
				*dest[1].(**time.Time) = nil
				*dest[2].(*time.Time) = time.Now().Add(time.Hour)
				*dest[3].(**uuid.UUID) = nil
				return nil
			},
			func(dest ...any) error { *dest[0].(*bool) = false; return nil },
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			return pgconn.CommandTag{}, &SimpleError{msg: "insert fail"}
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestEnroll_OK_WithPreDeviceID(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	preDevID := uuid.New()
	execCount := 0
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			// enrollment_tokens
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New()
				*dest[1].(**time.Time) = nil
				*dest[2].(*time.Time) = time.Now().Add(time.Hour)
				*dest[3].(**uuid.UUID) = &preDevID
				return nil
			},
			// udid exists check
			func(dest ...any) error { *dest[0].(*bool) = false; return nil },
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "v1.")
	assert.Equal(t, 2, execCount) // INSERT device + UPDATE token
}

func TestEnroll_OK_NewDeviceID(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New()
				*dest[1].(**time.Time) = nil
				*dest[2].(*time.Time) = time.Now().Add(time.Hour)
				*dest[3].(**uuid.UUID) = nil // no pre_device_id
				return nil
			},
			func(dest ...any) error { *dest[0].(*bool) = false; return nil },
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	body := `{"token":"t","udid":"U2","platform":"ios","name":"iPad","model":"iPad Air"}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll", strings.NewReader(body))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "v1.")
	assert.Contains(t, rec.Body.String(), "ios")
}

func TestEnroll_MarkTokenUsedError_NonFatal(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	execCount := 0
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New()
				*dest[1].(**time.Time) = nil
				*dest[2].(*time.Time) = time.Now().Add(time.Hour)
				*dest[3].(**uuid.UUID) = nil
				return nil
			},
			func(dest ...any) error { *dest[0].(*bool) = false; return nil },
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			if execCount == 1 {
				// INSERT device succeeds
				return pgconn.NewCommandTag("INSERT 0 1"), nil
			}
			// UPDATE token fails — but this is non-fatal
			return pgconn.CommandTag{}, &SimpleError{msg: "update fail"}
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U3","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	// Should still return 201 even though mark-used failed
	assert.Equal(t, http.StatusCreated, rec.Code)
}
