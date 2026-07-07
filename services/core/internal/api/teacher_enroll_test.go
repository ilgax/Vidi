package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
		queryRowScanFns: []func(...any) error{
			// atomic CTE returns ErrNoRows (token not found/used/expired)
			func(_ ...any) error { return pgx.ErrNoRows },
			// existence check: token does NOT exist → 404
			func(dest ...any) error { *dest[0].(*bool) = false; return nil },
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"bad-token","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestEnroll_TokenAlreadyUsed(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			// atomic CTE returns ErrNoRows (used_at IS NULL filter fails)
			func(_ ...any) error { return pgx.ErrNoRows },
			// existence check: token DOES exist → 409
			func(dest ...any) error { *dest[0].(*bool) = true; return nil },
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
	// Expired tokens are rejected by the same atomic CTE (expires_at > $4 fails),
	// so the behavior is identical to "already used" from the mock's perspective.
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(_ ...any) error { return pgx.ErrNoRows },
			func(dest ...any) error { *dest[0].(*bool) = true; return nil },
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code)
}

func TestEnroll_UDIDAlreadyEnrolled(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			// atomic CTE fails with a unique-constraint violation (duplicate UDID)
			func(_ ...any) error {
				return &SimpleError{msg: "duplicate key value violates unique constraint"}
			},
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "already enrolled")
}

func TestEnroll_CTEGenericError(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			func(_ ...any) error { return &SimpleError{msg: "connection reset"} },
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
	stuID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			// atomic CTE succeeds — returns student_id and device_id (pre_device_id)
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = stuID
				*dest[1].(*uuid.UUID) = preDevID
				return nil
			},
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "v1.")
}

func TestEnroll_OK_NewDeviceID(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	stuID := uuid.New()
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(...any) error{
			// atomic CTE succeeds — returns student_id and a freshly generated device_id
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = stuID
				*dest[1].(*uuid.UUID) = devID
				return nil
			},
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

// TestEnroll_ConcurrentSameTokenAtomic verifies that the CTE uses FOR UPDATE
// so concurrent enrollment attempts with the same token cannot both succeed.
func TestEnroll_ConcurrentSameTokenAtomic(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	stuID := uuid.New()
	devID := uuid.New()
	var sqlSeen string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			sqlSeen = sql
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = stuID
				*dest[1].(*uuid.UUID) = devID
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, sqlSeen, "FOR UPDATE")
	assert.Contains(t, sqlSeen, "used_at IS NULL")
	assert.NotContains(t, sqlSeen, "ON CONFLICT DO NOTHING")
	assert.Less(t, strings.Index(sqlSeen, "INSERT INTO devices"), strings.Index(sqlSeen, "UPDATE enrollment_tokens"))
}

func TestEnroll_DeviceConflictCannotConsumeToken(t *testing.T) {
	var sqlSeen string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			sqlSeen = sql
			return &MockRow{ScanFunc: func(_ ...any) error {
				return &SimpleError{msg: "duplicate key value violates unique constraint"}
			}}
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.NotContains(t, sqlSeen, "ON CONFLICT DO NOTHING")
	assert.Less(t, strings.Index(sqlSeen, "INSERT INTO devices"), strings.Index(sqlSeen, "UPDATE enrollment_tokens"))
}

// unused import guard — pgconn may be needed by other tests in the package.
var _ = pgconn.CommandTag{}
var _ = errors.Is
