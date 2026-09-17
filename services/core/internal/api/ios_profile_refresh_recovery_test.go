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

func TestRefreshProfileListForTeacher_NudgesRecentPendingCommand(t *testing.T) {
	deviceID := uuid.New()
	createdAt := time.Now().UTC().Add(-time.Minute)
	pushes := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/push/enr-ios-1", r.URL.Path)
		pushes++
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	oldURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	t.Cleanup(func() { nanomdmApiUrl = oldURL })

	oldPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT EXISTS"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = true
					return nil
				}}
			case strings.Contains(sql, "SELECT created_at FROM mdm_commands"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*time.Time) = createdAt
					return nil
				}}
			default:
				return &MockRow{}
			}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE mdm_commands") {
				t.Fatal("recent pending ProfileList must not be retired")
			}
			if strings.Contains(sql, "INSERT INTO mdm_commands") {
				t.Fatal("recent pending ProfileList must not be duplicated")
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	t.Cleanup(func() { db.Pool = oldPool })

	require.NoError(t, refreshProfileListForTeacher(context.Background(), deviceID, "enr-ios-1"))
	assert.Equal(t, 1, pushes)
}

func TestRefreshProfileListForTeacher_ReplacesStalePendingCommand(t *testing.T) {
	deviceID := uuid.New()
	createdAt := time.Now().UTC().Add(-manualProfileListPendingStaleness - time.Minute)
	existsChecks := 0
	retired := 0
	inserted := 0
	puts := 0
	pushes := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			assert.Equal(t, "/v1/enqueue/enr-ios-1", r.URL.Path)
			puts++
		case http.MethodGet:
			pushes++
		default:
			t.Errorf("unexpected NanoMDM method %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	oldURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	t.Cleanup(func() { nanomdmApiUrl = oldURL })

	oldPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT EXISTS"):
				existsChecks++
				exists := existsChecks == 1
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = exists
					return nil
				}}
			case strings.Contains(sql, "SELECT created_at FROM mdm_commands"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*time.Time) = createdAt
					return nil
				}}
			default:
				return &MockRow{}
			}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			switch {
			case strings.Contains(sql, "UPDATE mdm_commands"):
				retired++
			case strings.Contains(sql, "INSERT INTO mdm_commands"):
				inserted++
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	t.Cleanup(func() { db.Pool = oldPool })

	require.NoError(t, refreshProfileListForTeacher(context.Background(), deviceID, "enr-ios-1"))
	assert.Equal(t, 2, existsChecks)
	assert.Equal(t, 1, retired)
	assert.Equal(t, 1, inserted)
	assert.Equal(t, 1, puts)
	assert.Equal(t, 0, pushes)
}
