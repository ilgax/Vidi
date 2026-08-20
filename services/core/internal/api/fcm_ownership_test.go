package api

import (
	"context"
	"errors"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestLoadTeacherFCMTokensUsesAllTableRegistrationsAndIgnoresStaleLegacyValue(t *testing.T) {
	oldPool := db.Pool
	t.Cleanup(func() { db.Pool = oldPool })
	teacherID := uuid.New()
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &MockRows{data: [][]any{{"browser-a"}, {"browser-b"}, {"browser-a"}}}, nil
		},
	}

	got := loadTeacherFCMTokens(context.Background(), teacherID, stringPtr("stale-legacy"))
	if len(got) != 2 || got[0] != "browser-a" || got[1] != "browser-b" {
		t.Fatalf("FCM registrations = %v, want table-owned browser-a/browser-b only", got)
	}
}

func TestLoadTeacherFCMTokensFallsBackToLegacyDuringMigration(t *testing.T) {
	oldPool := db.Pool
	t.Cleanup(func() { db.Pool = oldPool })
	db.Pool = &MockDB{
		QueryFunc: func(context.Context, string, ...any) (pgx.Rows, error) {
			return nil, errors.New("user_fcm_tokens table is not installed yet")
		},
	}

	got := loadTeacherFCMTokens(context.Background(), uuid.New(), stringPtr("legacy"))
	if len(got) != 1 || got[0] != "legacy" {
		t.Fatalf("legacy FCM fallback = %v, want [legacy]", got)
	}
}

func stringPtr(value string) *string { return &value }
