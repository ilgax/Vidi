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
	"github.com/stretchr/testify/require"
)

// ── Teacher iOS endpoints — ownership + safe command issuance ────────────────

func iosOwnerPool(teacherID, studentID, deviceID uuid.UUID) *MockDB {
	return &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "COALESCE(d.udid") {
				return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
			}
			switch {
			case strings.Contains(sql, "SELECT u.created_by"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = teacherID
					return nil
				}}
			case strings.Contains(sql, "SELECT udid, platform FROM devices"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "enr-ios-1"
					*dest[1].(*string) = "ios"
					return nil
				}}
			case strings.Contains(sql, "FROM devices WHERE id") && strings.Contains(sql, "udid"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "enr-ios-1"
					return nil
				}}
			case strings.Contains(sql, "SELECT EXISTS"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			case strings.Contains(sql, "FROM mdm_inventory"):
				return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
			case strings.Contains(sql, "MAX(captured_at) FROM mdm_installed_apps"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(**time.Time) = nil
					return nil
				}}
			}
			_ = studentID
			_ = deviceID
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("OK"), nil
		},
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{}, nil
		},
	}
}

func TestTeacherIOS_RefreshStatus_OwnedOK(t *testing.T) {
	stubNanoEnqueue(t)
	teacherID := uuid.New()
	studentID := uuid.New()
	deviceID := uuid.New()

	old := db.Pool
	db.Pool = iosOwnerPool(teacherID, studentID, deviceID)
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/api/teacher/devices/"+deviceID.String()+"/ios/refresh", nil),
		"id", deviceID.String()), teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherRefreshIOSStatus(rec, req)
	assert.Equal(t, http.StatusAccepted, rec.Code)
}

func TestTeacherIOS_RefreshStatus_UnOwnedForbidden(t *testing.T) {
	stubNanoEnqueue(t)
	teacherID := uuid.New()
	studentID := uuid.New()
	deviceID := uuid.New()

	old := db.Pool
	mock := iosOwnerPool(teacherID, studentID, deviceID)
	mock.QueryRowFunc = func(_ context.Context, sql string, _ ...any) pgx.Row {
		if strings.Contains(sql, "SELECT u.created_by") {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = uuid.New() // different teacher
				return nil
			}}
		}
		return &MockRow{}
	}
	db.Pool = mock
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/api/teacher/devices/"+deviceID.String()+"/ios/refresh", nil),
		"id", deviceID.String()), teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherRefreshIOSStatus(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestTeacherIOS_RefreshApps_RejectsAndroid(t *testing.T) {
	stubNanoEnqueue(t)
	teacherID := uuid.New()
	deviceID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "COALESCE(d.udid") {
				return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
			}
			if strings.Contains(sql, "SELECT udid, platform") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "android-udid"
					*dest[1].(*string) = "android"
					return nil
				}}
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = teacherID
				return nil
			}}
		},
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{}, nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/api/teacher/devices/"+deviceID.String()+"/ios/apps/refresh", nil),
		"id", deviceID.String()), teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherRefreshIOSApps(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestRepairToken_CannotAccessTeacherEndpoints(t *testing.T) {
	// A repair token is not a teacher JWT; RequireTeacher rejects Bearer
	// tokens that are not valid JWTs. This asserts the separation contract.
	t.Setenv("SECRET_KEY", "test-secret")
	req := httptest.NewRequest(http.MethodGet, "/api/teacher/devices", nil)
	req.Header.Set("Authorization", "Bearer repair-token-abcdef")
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestTeacherIOS_ListApps_Ownership(t *testing.T) {
	teacherID := uuid.New()
	studentID := uuid.New()
	deviceID := uuid.New()

	old := db.Pool
	db.Pool = iosOwnerPool(teacherID, studentID, deviceID)
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodGet, "/api/teacher/devices/"+deviceID.String()+"/ios/apps", nil),
		"id", deviceID.String()), teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherListIOSApps(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestAttachIOSStatus_NoInventoryDoesNotCrash(t *testing.T) {
	teacherID := uuid.New()
	studentID := uuid.New()
	deviceID := uuid.New()

	old := db.Pool
	db.Pool = iosOwnerPool(teacherID, studentID, deviceID)
	defer func() { db.Pool = old }()

	d := &deviceResponse{ID: deviceID.String(), Platform: "ios", Status: "active"}
	require.NotPanics(t, func() { attachIOSStatus(context.Background(), d) })
	assert.NotNil(t, d.IOS)
	assert.Equal(t, "enrolled", d.IOS.MdmState)
}

func TestAttachIOSStatus_StaleDNSKeepsHistoryButIsMissing(t *testing.T) {
	deviceID := uuid.New()
	// Stale relative to the 2h DNS-silence threshold.
	stale := time.Now().Add(-3 * time.Hour)
	readyAt := time.Now().Add(-24 * time.Hour)
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "COALESCE(d.udid") {
				return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
			}
			switch {
			case strings.Contains(sql, "FROM mdm_inventory"):
				return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
			case strings.Contains(sql, "FROM mdm_profiles"):
				return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
			case strings.Contains(sql, "last_dns_at"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(**time.Time) = &stale
					*dest[1].(*bool) = false
					return nil
				}}
			case strings.Contains(sql, "SELECT platform, management_ready_at, enrolled_at"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "ios"
					*dest[1].(**time.Time) = &readyAt
					*dest[2].(*time.Time) = time.Now().Add(-24 * time.Hour)
					return nil
				}}
			default:
				return &MockRow{}
			}
		},
	}
	defer func() { db.Pool = old }()

	d := &deviceResponse{
		ID:              deviceID.String(),
		Platform:        "ios",
		Status:          "active",
		GracePeriodMins: 20,
	}
	attachIOSStatus(context.Background(), d)

	if d.IOS == nil {
		t.Fatal("expected iOS status")
	}
	assert.Equal(t, "missing", d.IOS.DNSState)
	if assert.NotNil(t, d.IOS.DNSLastActivity) {
		assert.WithinDuration(t, stale, *d.IOS.DNSLastActivity, time.Second)
	}
}
