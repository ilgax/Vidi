package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestScoreCheckin_DevModeSkips(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	SetDevMode(devID, true)
	defer SetDevMode(devID, false)

	score, err := ScoreCheckin(context.Background(), devID, stuID, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if score != 0 {
		t.Errorf("dev mode should skip scoring, got score %d", score)
	}
}

func TestScoreCheckin_NoIPInfo_LowScore(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()

	// Mock: no schedules (Query returns empty rows → hasSchedules=false → always monitored),
	// isDeviceSilent → grace query fails (uses default), recent-DNS returns false (silent),
	// hasUnresolvedAlert → count=0, alert INSERT returns ErrNoRows (no alert needed)
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &MockRows{}, nil // no schedules → always active
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				switch {
				case strings.Contains(sql, "INSERT INTO alerts"):
					return pgx.ErrNoRows
				case strings.Contains(sql, "grace_period_mins"):
					return &SimpleError{msg: "no rows"} // falls back to default grace
				case strings.Contains(sql, "MAX(queried_at)"):
					*dest[1].(*bool) = false // no fresh DNS activity → silent
					return nil
				case strings.Contains(sql, "count"):
					*dest[0].(*int) = 0 // no prior alerts
					return nil
				default:
					return nil
				}
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	score, err := ScoreCheckin(context.Background(), devID, stuID, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// With no IP info, only silence score can be added. The exact value depends
	// on SCORE_DNS_SILENCE env. Just verify it's non-negative and no error.
	if score < 0 {
		t.Errorf("score should be non-negative, got %d", score)
	}
}

func TestScoreCheckin_DatacenterIP(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &MockRows{}, nil // no schedules → always active
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				switch {
				case strings.Contains(sql, "INSERT INTO alerts"):
					return pgx.ErrNoRows
				case strings.Contains(sql, "grace_period_mins"):
					return &SimpleError{msg: "no rows"}
				case strings.Contains(sql, "MAX(queried_at)"):
					*dest[1].(*bool) = true // fresh DNS activity → not silent
					return nil
				case strings.Contains(sql, "count"):
					*dest[0].(*int) = 0
					return nil
				default:
					return nil
				}
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	ipInfo := &intel.IPInfo{IPType: "datacenter", Country: "", ASN: "AS12345"}
	score, err := ScoreCheckin(context.Background(), devID, stuID, ipInfo, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// datacenter score = 3, no foreign country (Country is empty)
	if score != scoreDatacenter {
		t.Errorf("expected score %d for datacenter, got %d", scoreDatacenter, score)
	}
}

func TestScoreCheckin_VPNProvider(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()

	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &MockRows{}, nil
		},
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				switch {
				case strings.Contains(sql, "INSERT INTO alerts"):
					return pgx.ErrNoRows
				case strings.Contains(sql, "grace_period_mins"):
					return &SimpleError{msg: "no rows"}
				case strings.Contains(sql, "MAX(queried_at)"):
					*dest[1].(*bool) = true
					return nil
				case strings.Contains(sql, "count"):
					*dest[0].(*int) = 0
					return nil
				default:
					return nil
				}
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	ipInfo := &intel.IPInfo{IPType: "vpn", IsVPN: true, Country: "US", ASN: "AS999"}
	score, _ := ScoreCheckin(context.Background(), devID, stuID, ipInfo, nil)
	// VPN score should be at least datacenter + vpn provider scores.
	minExpected := scoreDatacenter + scoreVpnProvider
	if score < minExpected {
		t.Errorf("expected score >= %d for VPN, got %d", minExpected, score)
	}
}

func TestIsDeviceSilent_WithExplicitGrace(t *testing.T) {
	devID := uuid.New()
	grace := 15
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[1].(*bool) = true // fresh DNS activity
			return nil
		},
	}
	defer func() { db.Pool = old }()

	silent, err := isDeviceSilent(context.Background(), devID, &grace)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if silent {
		t.Error("device with DNS activity should not be silent")
	}
}

func TestV261_IsDeviceSilentWarmupSharesExplicitGraceQuery(t *testing.T) {
	devID := uuid.New()
	grace := 15
	readyAt := time.Now().Add(-5 * time.Minute)
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				switch {
				case strings.Contains(sql, "MAX(queried_at)"):
					*dest[1].(*bool) = false // no fresh DNS activity; readiness controls warm-up
				case strings.Contains(sql, "SELECT platform"):
					*dest[0].(*string) = "ios"
					*dest[1].(**time.Time) = &readyAt
					*dest[2].(*time.Time) = time.Now().Add(-time.Hour)
				default:
					t.Fatalf("unexpected silence query: %s", sql)
				}
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	silent, err := isDeviceSilent(context.Background(), devID, &grace)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if silent {
		t.Fatal("a device inside enrollment warm-up must not be silent")
	}
}

func TestIsDeviceSilent_NoActivity(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(sql, "grace_period_mins") {
					return &SimpleError{msg: "no rows"} // falls back to default
				}
				if strings.Contains(sql, "MAX(queried_at)") {
					// Recent-DNS query: no fresh DNS activity.
					*dest[1].(*bool) = false
					return nil
				}
				// A legacy Android device beyond its enrollment grace period.
				*dest[0].(*string) = "android"
				*dest[2].(*time.Time) = time.Now().Add(-time.Hour)
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	silent, _ := isDeviceSilent(context.Background(), devID, nil)
	if !silent {
		t.Error("device with no DNS activity should be silent")
	}
}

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

func TestCheckRemoval_AlreadyRemoved(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	removed, err := CheckRemoval(context.Background(), devID, time.Now(), stuID, 30, "removed")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if removed {
		t.Error("already removed device should not be flagged for removal")
	}
}

func TestCheckRemoval_RecentCheckin(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	removed, _ := CheckRemoval(context.Background(), devID, time.Now(), stuID, 30, "active")
	if removed {
		t.Error("recent checkin should not trigger removal")
	}
}

func TestCheckRemoval_StaleCheckin(t *testing.T) {
	devID := uuid.New()
	stuID := uuid.New()
	staleTime := time.Now().Add(-2 * time.Hour)
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = stuID
			return nil
		},
	}
	defer func() { db.Pool = old }()

	removed, _ := CheckRemoval(context.Background(), devID, staleTime, stuID, 30, "active")
	if !removed {
		t.Error("stale checkin should trigger removal")
	}
}
