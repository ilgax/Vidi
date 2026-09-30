package api

import (
	"context"
	"encoding/json"
	"errors"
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

// The maintenance_mode row is written the first time maintenance is toggled.
// Until then maintenance is off; only a real query failure is an error.
func TestIsMaintenanceMode(t *testing.T) {
	old := db.Pool
	t.Cleanup(func() { db.Pool = old })
	for _, c := range []struct {
		name    string
		scan    func(...any) error
		want    bool
		wantErr bool
	}{
		{"never toggled", func(...any) error { return pgx.ErrNoRows }, false, false},
		{"enabled", func(dest ...any) error { *dest[0].(*json.RawMessage) = json.RawMessage("true"); return nil }, true, false},
		{"disabled", func(dest ...any) error { *dest[0].(*json.RawMessage) = json.RawMessage("false"); return nil }, false, false},
		{"query failed", func(...any) error { return errors.New("connection refused") }, false, true},
	} {
		db.Pool = &MockDB{queryRowScanFn: c.scan}
		on, err := IsMaintenanceMode(context.Background())
		if on != c.want || (err != nil) != c.wantErr {
			t.Errorf("%s: got %v, %v", c.name, on, err)
		}
	}
}
