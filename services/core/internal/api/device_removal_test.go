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
	"github.com/stretchr/testify/require"
)

func TestMarkDeviceRemovedResolvesLiveAlertsAndCreatesOneTerminalAlert(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	resolvedID := uuid.New()
	createdID := uuid.New()
	var executed []string
	var queried []string
	inserted := false

	oldPool, oldHub := db.Pool, GlobalHub
	t.Cleanup(func() { db.Pool, GlobalHub = oldPool, oldHub })
	deviceToStudentCache.Store(deviceID, dnsDeviceIdentity{studentID: studentID})
	SetDevMode(deviceID, true)
	t.Cleanup(func() {
		deviceToStudentCache.Delete(deviceID)
		SetDevMode(deviceID, false)
	})
	GlobalHub = NewHub()
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			executed = append(executed, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		QueryFunc: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			queried = append(queried, sql)
			if strings.Contains(sql, "type IN") {
				return &FuncRows{scanFns: []func(...any) error{
					func(dest ...any) error {
						*dest[0].(*uuid.UUID) = resolvedID
						*dest[1].(*string) = "silent"
						return nil
					},
				}}, nil
			}
			return &FuncRows{}, nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(sql, "INSERT INTO alerts") {
					inserted = true
					*dest[0].(*uuid.UUID) = createdID
				}
				return nil
			}}
		},
	}

	require.NoError(t, markDeviceRemoved(context.Background(), deviceID, studentID, "test checkout"))
	require.Len(t, executed, 1)
	require.Contains(t, executed[0], "status = 'removed'")
	require.Len(t, queried, 2)
	require.Contains(t, queried[0], "protection_degraded")
	require.Contains(t, queried[0], "android_user_switch")
	require.Contains(t, queried[1], "canonical")
	// The helper's SQL retains all stale live-state alerts and emits a single
	// INSERT ... WHERE NOT EXISTS for the terminal removed alert.
	require.True(t, inserted)
	_, cached := deviceToStudentCache.Load(deviceID)
	require.False(t, cached)
	require.False(t, IsDevMode(deviceID))
}

func TestPurgeRemovedDeviceRequiresTerminalState(t *testing.T) {
	deviceID := uuid.New()
	oldPool := db.Pool
	t.Cleanup(func() { db.Pool = oldPool })

	var statements []string
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(sql, "SELECT removed_at") {
					removedAt := time.Now().UTC()
					*dest[0].(**time.Time) = &removedAt
				}
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statements = append(statements, sql)
			return pgconn.NewCommandTag("DELETE 1"), nil
		},
	}

	require.NoError(t, purgeRemovedDevice(context.Background(), deviceID))
	require.Contains(t, strings.Join(statements, "\n"), "enrollment_tokens")
	require.Contains(t, strings.Join(statements, "\n"), "dns_log_receipts")
	require.Contains(t, strings.Join(statements, "\n"), "DELETE FROM devices")
}

func TestPurgeRemovedDeviceRejectsActiveDevice(t *testing.T) {
	deviceID := uuid.New()
	oldPool := db.Pool
	t.Cleanup(func() { db.Pool = oldPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(**time.Time) = nil
				return nil
			}}
		},
	}

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", deviceID.String()),
		teacherCtx{Role: "dev"})
	rec := httptest.NewRecorder()
	HandleTeacherPurgeDevice(rec, req)
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestPurgeDeviceIsDevOnly(t *testing.T) {
	deviceID := uuid.New()
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", nil), "id", deviceID.String()),
		teacherCtx{Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherPurgeDevice(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)
}
