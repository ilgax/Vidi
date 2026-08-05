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
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

func enrollmentTokenScanFn(
	tokenID, studentID uuid.UUID,
	usedAt *time.Time,
	expiresAt time.Time,
	preDeviceID *uuid.UUID,
) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = tokenID
		*dest[1].(*uuid.UUID) = studentID
		*dest[2].(**time.Time) = usedAt
		*dest[3].(*time.Time) = expiresAt
		*dest[4].(**uuid.UUID) = preDeviceID
		return nil
	}
}

func enrollmentDeviceScanFn(deviceID uuid.UUID, status string) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = deviceID
		*dest[1].(*string) = status
		return nil
	}
}

func enrollmentIDScanFn(id uuid.UUID) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = id
		return nil
	}
}

func enrollmentRequest() *http.Request {
	return httptest.NewRequest(http.MethodPost, "/api/mdm/enroll",
		strings.NewReader(`{"token":"t","udid":"U1","platform":"android"}`))
}

func setEnrollmentDB(t *testing.T, mock *MockDB) {
	t.Helper()
	old := db.Pool
	db.Pool = mock
	t.Cleanup(func() { db.Pool = old })
}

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
	setEnrollmentDB(t, &MockDB{
		queryRowScanFns: []func(...any) error{
			func(_ ...any) error { return pgx.ErrNoRows },
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), "invalid enrollment token")
}

func TestEnroll_TokenAlreadyUsed(t *testing.T) {
	studentID := uuid.New()
	usedAt := time.Now().UTC().Add(-time.Hour)
	setEnrollmentDB(t, &MockDB{
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, &usedAt, time.Now().UTC().Add(time.Hour), nil),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "already been used")
}

func TestEnroll_TokenExpired(t *testing.T) {
	studentID := uuid.New()
	setEnrollmentDB(t, &MockDB{
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(-time.Hour), nil),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "expired")
}

func TestEnroll_NormalEnrollment(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	studentID := uuid.New()
	deviceID := uuid.New()
	var execSQL []string
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQL = append(execSQL, sql)
			return pgconn.NewCommandTag("DELETE 0"), nil
		},
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), nil),
			func(_ ...any) error { return pgx.ErrNoRows },
			enrollmentIDScanFn(deviceID),
			enrollmentIDScanFn(studentID),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "v1.")
	assert.Contains(t, execSQL[0], "pg_advisory_xact_lock")
}

func TestEnroll_OK_WithPreDeviceID(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	preDeviceID := uuid.New()
	studentID := uuid.New()
	setEnrollmentDB(t, &MockDB{
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), &preDeviceID),
			func(_ ...any) error { return pgx.ErrNoRows },
			enrollmentIDScanFn(preDeviceID),
			enrollmentIDScanFn(studentID),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "v1.")
}

func TestEnroll_ReplacesRemovedDevice(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	studentID := uuid.New()
	oldDeviceID := uuid.New()
	newDeviceID := uuid.New()
	var execSQL []string
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQL = append(execSQL, sql)
			if strings.Contains(sql, "DELETE FROM devices") {
				return pgconn.NewCommandTag("DELETE 1"), nil
			}
			return pgconn.NewCommandTag("SELECT 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), nil),
			enrollmentDeviceScanFn(oldDeviceID, "removed"),
			enrollmentIDScanFn(newDeviceID),
			enrollmentIDScanFn(studentID),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "v1.")
	assert.Contains(t, execSQL[0], "pg_advisory_xact_lock")
	assert.Contains(t, execSQL[1], "DELETE FROM devices")
	assert.Contains(t, execSQL[1], "status = 'removed'")
}

func TestEnroll_ActiveDeviceConflictDoesNotConsumeToken(t *testing.T) {
	studentID := uuid.New()
	activeDeviceID := uuid.New()
	var execSQL []string
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQL = append(execSQL, sql)
			return pgconn.NewCommandTag("SELECT 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), nil),
			enrollmentDeviceScanFn(activeDeviceID, "active"),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "device is already enrolled\n", rec.Body.String())
	assert.Len(t, execSQL, 1)
	assert.NotContains(t, execSQL[0], "DELETE FROM devices")
}

func TestEnroll_UsedTokenDoesNotDeleteRemovedDevice(t *testing.T) {
	usedAt := time.Now().UTC().Add(-time.Hour)
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			t.Fatal("used token must not acquire the UDID lock or delete a device")
			return pgconn.CommandTag{}, nil
		},
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), uuid.New(), &usedAt, time.Now().UTC().Add(time.Hour), nil),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusConflict, rec.Code)
}

func TestEnroll_InsertionFailureDoesNotConsumeToken(t *testing.T) {
	studentID := uuid.New()
	var querySQL []string
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("DELETE 1"), nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			querySQL = append(querySQL, sql)
			switch {
			case strings.Contains(sql, "FROM enrollment_tokens"):
				return &MockRow{ScanFunc: enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), nil)}
			case strings.Contains(sql, "FROM devices"):
				return &MockRow{ScanFunc: enrollmentDeviceScanFn(uuid.New(), "removed")}
			case strings.Contains(sql, "INSERT INTO devices"):
				return &MockRow{ScanFunc: func(_ ...any) error { return &SimpleError{msg: "insert failed"} }}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error { return &SimpleError{msg: "unexpected query"} }}
			}
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, strings.Join(querySQL, "\n"), "UPDATE enrollment_tokens")
}
