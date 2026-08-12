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

	score, err := ScoreCheckin(context.Background(), devID, stuID, nil)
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
	// isDeviceSilent → stale last_dns_at (silent), hasUnresolvedAlert → count=0,
	// alert INSERT returns ErrNoRows (no alert needed)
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
				case strings.Contains(sql, "last_dns_at"):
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

	score, err := ScoreCheckin(context.Background(), devID, stuID, nil)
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
				case strings.Contains(sql, "last_dns_at"):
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
	score, err := ScoreCheckin(context.Background(), devID, stuID, ipInfo)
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
				case strings.Contains(sql, "last_dns_at"):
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
	score, _ := ScoreCheckin(context.Background(), devID, stuID, ipInfo)
	// VPN score should be at least datacenter + vpn provider scores.
	minExpected := scoreDatacenter + scoreVpnProvider
	if score < minExpected {
		t.Errorf("expected score >= %d for VPN, got %d", minExpected, score)
	}
}

func TestIsDeviceSilent_WithFreshDNS(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[1].(*bool) = true // fresh DNS activity
			return nil
		},
	}
	defer func() { db.Pool = old }()

	silent, err := isDeviceSilent(context.Background(), devID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if silent {
		t.Error("device with DNS activity should not be silent")
	}
}

func TestV261_IsDeviceSilentWarmupSharesReadinessBoundary(t *testing.T) {
	devID := uuid.New()
	readyAt := time.Now().Add(-5 * time.Minute)
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				switch {
				case strings.Contains(sql, "last_dns_at"):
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

	silent, err := isDeviceSilent(context.Background(), devID)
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
				if strings.Contains(sql, "last_dns_at") {
					// Recent-DNS query: no fresh DNS activity.
					*dest[0].(**time.Time) = nil
					*dest[1].(*bool) = false
					return nil
				}
				// A legacy Android device beyond its enrollment warm-up window.
				*dest[0].(*string) = "android"
				*dest[2].(*time.Time) = time.Now().Add(-3 * time.Hour)
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	silent, _ := isDeviceSilent(context.Background(), devID)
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

// A device explicitly reporting emergency DNS fallback (dns_protection =
// degraded) is never scored silent: no Vidi logs are expected while the
// client resolves through its underlying network. The degraded flag comes
// from the same row the scoring path already loads.
func TestIsDeviceSilent_DegradedDNSProtectionIsNotSilent(t *testing.T) {
	devID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				if !strings.Contains(sql, "last_dns_at") {
					t.Fatalf("unexpected silence query: %s", sql)
				}
				*dest[0].(**time.Time) = nil                    // no recent Vidi DNS
				*dest[1].(*bool) = false                        // not fresh
				*dest[2].(**time.Time) = nil                    // no recovery grace
				*dest[3].(*bool) = true                         // degraded reported
				return nil
			}}
		},
	}
	defer func() { db.Pool = old }()

	silent, err := isDeviceSilent(context.Background(), devID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if silent {
		t.Fatal("a device in emergency DNS fallback must not be scored silent")
	}
}
