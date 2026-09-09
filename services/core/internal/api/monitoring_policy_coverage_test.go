package api

import (
	"context"
	"testing"

	"core/internal/db"

	"github.com/jackc/pgx/v5"
)

func TestMustMarshal_Valid(t *testing.T) {
	out := MustMarshal(map[string]string{"key": "val"})
	if string(out) != `{"key":"val"}` {
		t.Errorf("unexpected marshal: %s", string(out))
	}
}

func TestIsMaintenanceMode_NotSet(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return pgx.ErrNoRows },
	}
	defer func() { db.Pool = old }()

	on, err := IsMaintenanceMode(context.Background())
	if on {
		t.Error("should be false when no setting")
	}
	if err == nil {
		t.Error("should return error when query fails")
	}
}
