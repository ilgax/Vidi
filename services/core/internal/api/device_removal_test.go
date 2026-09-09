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
