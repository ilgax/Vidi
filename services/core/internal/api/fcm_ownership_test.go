package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestLoadTeacherFCMTokensUsesAllActiveTableRegistrations(t *testing.T) {
	oldPool := db.Pool
	t.Cleanup(func() { db.Pool = oldPool })
	teacherID := uuid.New()
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
			if !strings.Contains(sql, "JOIN users u ON u.id = t.user_id") ||
				!strings.Contains(sql, "u.is_active = true") ||
				!strings.Contains(sql, "u.role IN ('teacher', 'dev')") ||
				len(args) != 1 || args[0] != teacherID {
				t.Fatalf("FCM lookup must require the active account that owns the token: %s %v", sql, args)
			}
			return &MockRows{data: [][]any{{"browser-a"}, {"browser-b"}, {"browser-a"}, {""}}}, nil
		},
		QueryRowFunc: func(context.Context, string, ...any) pgx.Row {
			t.Fatal("successful table lookup must not read a stale legacy token")
			return nil
		},
	}

	got := loadTeacherFCMTokens(context.Background(), teacherID)
	if len(got) != 2 || got[0] != "browser-a" || got[1] != "browser-b" {
		t.Fatalf("FCM registrations = %v, want table-owned browser-a/browser-b only", got)
	}
}

func TestLoadTeacherFCMTokensDoesNotResurrectLegacyRegistrations(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "no registrations"},
		{name: "connection failure", err: errors.New("connection lost")},
		{name: "permission denied", err: &pgconn.PgError{Code: "42501"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldPool := db.Pool
			t.Cleanup(func() { db.Pool = oldPool })
			db.Pool = &MockDB{
				QueryFunc: func(context.Context, string, ...any) (pgx.Rows, error) {
					if tc.err != nil {
						return nil, tc.err
					}
					return &MockRows{}, nil
				},
				QueryRowFunc: func(context.Context, string, ...any) pgx.Row {
					t.Fatal("must not resurrect a legacy registration")
					return nil
				},
			}
			if got := loadTeacherFCMTokens(context.Background(), uuid.New()); len(got) != 0 {
				t.Fatalf("FCM registrations = %v, want none", got)
			}
		})
	}
}

func TestLoadTeacherFCMTokensMigrationFallbackRechecksActiveAccount(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		token string
	}{
		{name: "active", token: "current-legacy"},
		{name: "disabled", err: pgx.ErrNoRows},
		{name: "deleted", err: pgx.ErrNoRows},
		{name: "revoked"},
		{name: "lookup failure", err: errors.New("connection lost")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldPool := db.Pool
			t.Cleanup(func() { db.Pool = oldPool })
			teacherID := uuid.New()
			db.Pool = &MockDB{
				QueryFunc: func(context.Context, string, ...any) (pgx.Rows, error) {
					return nil, &pgconn.PgError{Code: "42P01"}
				},
				QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
					if !strings.Contains(sql, "is_active = true") ||
						!strings.Contains(sql, "role IN ('teacher', 'dev')") ||
						len(args) != 1 || args[0] != teacherID {
						t.Fatalf("legacy fallback must recheck the active recipient: %s %v", sql, args)
					}
					return &MockRow{ScanFunc: func(dest ...any) error {
						if tc.err != nil {
							return tc.err
						}
						if tc.token != "" {
							*dest[0].(**string) = &tc.token
						}
						return nil
					}}
				},
			}
			got := loadTeacherFCMTokens(context.Background(), teacherID)
			if tc.token != "" {
				if len(got) != 1 || got[0] != tc.token {
					t.Fatalf("legacy fallback = %v, want [%s]", got, tc.token)
				}
			} else if len(got) != 0 {
				t.Fatalf("legacy fallback = %v, want none", got)
			}
		})
	}
}

func TestBroadcastAlertSkipsInactiveOrMissingTeacher(t *testing.T) {
	oldPool, oldHub := db.Pool, GlobalHub
	t.Cleanup(func() { db.Pool, GlobalHub = oldPool, oldHub })
	GlobalHub = NewHub()
	teacherID, studentID := uuid.New(), uuid.New()
	client := &Client{TeacherID: teacherID.String(), send: make(chan []byte, 1)}
	GlobalHub.Register(client)
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			if !strings.Contains(sql, "u.is_active = true") ||
				!strings.Contains(sql, "u.role IN ('teacher', 'dev')") ||
				len(args) != 1 || args[0] != studentID {
				t.Fatalf("broadcast must require an active teacher before loading device details: %s %v", sql, args)
			}
			return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
		},
		QueryFunc: func(context.Context, string, ...any) (pgx.Rows, error) {
			t.Fatal("inactive recipient must not load push registrations")
			return nil, nil
		},
	}
	BroadcastAlert(context.Background(), studentID, uuid.New(), uuid.New(), "removed", fcmThreshold, time.Now())
	select {
	case message := <-client.send:
		t.Fatalf("inactive recipient received a live alert: %s", message)
	default:
	}
}
