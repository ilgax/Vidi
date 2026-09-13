package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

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

func enrollmentDeviceScanFn(deviceID uuid.UUID, status string, studentIDs ...uuid.UUID) func(...any) error {
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = deviceID
		studentID := uuid.Nil
		if len(studentIDs) > 0 {
			studentID = studentIDs[0]
		}
		*dest[1].(*uuid.UUID) = studentID
		if status == "removed" {
			removedAt := time.Now().UTC()
			*dest[2].(**time.Time) = &removedAt
		} else {
			*dest[2].(**time.Time) = nil
		}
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

func TestEnroll_TokenLookupRequiresActiveStudent(t *testing.T) {
	var query string
	setEnrollmentDB(t, &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			query = sql
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, query, "users.role = 'student'")
	assert.Contains(t, query, "users.is_active = TRUE")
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

func TestEnroll_ReactivatesRemovedDeviceInPlace(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	studentID := uuid.New()
	oldDeviceID := uuid.New()
	var execSQL []string
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQL = append(execSQL, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), nil),
			enrollmentDeviceScanFn(oldDeviceID, "removed", studentID),
			enrollmentIDScanFn(studentID),
		},
	})

	deviceToStudentCache.Store(oldDeviceID, dnsDeviceIdentity{studentID: studentID})
	SetDevMode(oldDeviceID, true)
	t.Cleanup(func() {
		deviceToStudentCache.Delete(oldDeviceID)
		SetDevMode(oldDeviceID, false)
	})
	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "v1.")
	assert.Contains(t, execSQL[0], "pg_advisory_xact_lock")
	updates := []string{}
	for _, query := range execSQL {
		if strings.Contains(query, "UPDATE devices") {
			updates = append(updates, query)
		}
	}
	assert.Len(t, updates, 1)
	assert.Contains(t, strings.Join(updates, "\n"), "removed_at = NULL")
	assert.Contains(t, strings.Join(updates, "\n"), "status = 'active'")
	assert.Contains(t, strings.Join(updates, "\n"), "last_dns_at = NULL")
	assert.NotContains(t, strings.Join(execSQL, "\n"), "DELETE FROM devices")
	var response struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	returnedDeviceID, err := security.VerifyDeviceToken(response.Data.ID, "test-secret", "")
	assert.NoError(t, err)
	assert.Equal(t, oldDeviceID, returnedDeviceID)
	assert.False(t, IsDevMode(oldDeviceID))
	_, cached := deviceToStudentCache.Load(oldDeviceID)
	assert.False(t, cached)
}

func TestEnroll_ReactivationRejectsDifferentStudent(t *testing.T) {
	studentID := uuid.New()
	otherStudentID := uuid.New()
	oldDeviceID := uuid.New()
	var execSQL []string
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			execSQL = append(execSQL, sql)
			return pgconn.NewCommandTag("SELECT 1"), nil
		},
		queryRowScanFns: []func(...any) error{
			enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), nil),
			enrollmentDeviceScanFn(oldDeviceID, "removed", otherStudentID),
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "removed device belongs to another student")
	for _, query := range execSQL {
		assert.Contains(t, query, "pg_advisory_xact_lock")
	}
	assert.NotContains(t, strings.Join(execSQL, "\n"), "UPDATE devices")
	assert.NotContains(t, strings.Join(execSQL, "\n"), "DELETE FROM devices")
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
	for _, query := range execSQL {
		assert.Contains(t, query, "pg_advisory_xact_lock")
	}
	assert.NotContains(t, strings.Join(execSQL, "\n"), "DELETE FROM devices")
}

func TestEnroll_UsedTokenDoesNotDeleteRemovedDevice(t *testing.T) {
	usedAt := time.Now().UTC().Add(-time.Hour)
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, query string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(query, "hashtextextended(student_id::text") {
				return pgconn.NewCommandTag("SELECT 1"), nil
			}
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

func TestEnroll_ReactivationFailureDoesNotConsumeToken(t *testing.T) {
	studentID := uuid.New()
	oldDeviceID := uuid.New()
	var querySQL []string
	tokenConsumed := false
	setEnrollmentDB(t, &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE devices") {
				return pgconn.CommandTag{}, &SimpleError{msg: "reactivation failed"}
			}
			return pgconn.NewCommandTag("SELECT 1"), nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			querySQL = append(querySQL, sql)
			switch {
			case strings.Contains(sql, "FROM enrollment_tokens"):
				return &MockRow{ScanFunc: enrollmentTokenScanFn(uuid.New(), studentID, nil, time.Now().UTC().Add(time.Hour), nil)}
			case strings.Contains(sql, "FROM devices"):
				return &MockRow{ScanFunc: enrollmentDeviceScanFn(oldDeviceID, "removed", studentID)}
			case strings.Contains(sql, "UPDATE enrollment_tokens"):
				tokenConsumed = true
				return &MockRow{ScanFunc: enrollmentIDScanFn(studentID)}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error { return &SimpleError{msg: "unexpected query"} }}
			}
		},
	})

	rec := httptest.NewRecorder()
	HandleEnroll(rec, enrollmentRequest())
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotEmpty(t, querySQL)
	assert.False(t, tokenConsumed)
}
