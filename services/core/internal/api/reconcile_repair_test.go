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

// ── Desired-profile reconciliation ───────────────────────────────────────────

func stubNanoEnqueue(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	t.Cleanup(func() { nanomdmApiUrl = oldURL })
}

func TestReconcile_UnknownOSAndAuthenticationGateNoInstall(t *testing.T) {
	deviceID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "COALESCE(d.udid") {
				return &MockRow{ScanFunc: func(dest ...any) error { *dest[0].(*string) = "enr-1"; return nil }}
			}
			if strings.Contains(sql, "system_settings") {
				return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
			}
			if strings.Contains(sql, "FROM devices WHERE id") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "enr-1"
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "INSERT INTO mdm_commands") {
				t.Fatal("unknown OS must enqueue no commands")
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	require.NoError(t, reconcileDesiredProfilesAfterReport(context.Background(), deviceID))
}

func TestReconcile_MissingEnrollmentResolvedFirst(t *testing.T) {
	deviceID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	require.Error(t, reconcileDesiredProfilesAfterReport(context.Background(), deviceID))
}

// ── Profile presence states ──────────────────────────────────────────────────

func TestProfileState_UnknownWhenNoInventory(t *testing.T) {
	deviceID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
	}
	defer func() { db.Pool = old }()

	state, err := profileStateFor(context.Background(), deviceID, "com.example.vidi.profile")
	require.NoError(t, err)
	assert.Equal(t, profileStateUnknown, state)
}

func TestProfileState_CurrentWhenInstalled(t *testing.T) {
	deviceID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, query string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(query, "captured_at") {
					now := time.Now()
					*dest[0].(**time.Time) = &now
				} else {
					*dest[0].(*bool) = true
				}
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	state, err := profileStateFor(context.Background(), deviceID, "com.example.vidi.profile")
	require.NoError(t, err)
	assert.Equal(t, profileStateCurrent, state)
}
