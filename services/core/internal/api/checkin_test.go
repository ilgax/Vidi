package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestHandleCheckinMissingDeviceID(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.RemoteAddr = "1.2.3.4:12345"
	w := httptest.NewRecorder()

	HandleCheckin(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleCheckinIncludesTrustedServerTimeInSuccessfulResponse(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret-key")
	deviceID := uuid.MustParse("c64ec066-3df5-4082-8bb9-8a016a4772f1")
	studentID := uuid.New()
	validToken := security.GenerateDeviceToken(deviceID.String(), "test-secret-key")
	before := time.Now().UTC()

	old := db.Pool
	noRows := func(dest ...any) error { return &SimpleError{msg: "no rows in result set"} }
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			// 1: device->student resolution
			func(dest ...any) error {
				*dest[0].(*uuid.UUID) = studentID
				return nil
			},
			// 2: ResolveOfflineAlert — no unresolved offline alert
			noRows,
			// 3: derived device state read
			func(dest ...any) error {
				*dest[0].(**time.Time) = nil // removed_at
				*dest[1].(**time.Time) = nil // last_management_checkin
				*dest[2].(**time.Time) = nil // last_dns_at
				*dest[3].(*[]byte) = nil     // protection_health
				*dest[4].(**time.Time) = nil // dns_monitoring_resumed_at
				*dest[5].(*time.Time) = time.Now().UTC()
				*dest[6].(*bool) = false // vpn_suspected
				return nil
			},
			// 4+: screen-time pending lookup (no pending request)
			noRows,
			noRows,
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.Header.Set("X-Device-ID", validToken)
	req.RemoteAddr = "1.2.3.4:12345"
	w := httptest.NewRecorder()

	HandleCheckin(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var payload struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	raw, ok := payload.Data["server_time"].(string)
	if !ok || raw == "" {
		t.Fatalf("server_time missing from checkin data: %#v", payload.Data)
	}
	serverTime, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("server_time is not RFC3339Nano: %q (%v)", raw, err)
	}
	if serverTime.Before(before.Add(-2*time.Second)) || serverTime.After(time.Now().UTC().Add(2*time.Second)) {
		t.Fatalf("server_time %v is not near the heartbeat time", serverTime)
	}
	// Existing fields must be preserved.
	if _, ok := payload.Data["status"]; !ok {
		t.Fatalf("status field missing: %#v", payload.Data)
	}
	if _, ok := payload.Data["lock"]; !ok {
		t.Fatalf("lock field missing: %#v", payload.Data)
	}
}

// Ensure the server_time JSON matches the exact RFC3339Nano shape used by the
// Kotlin Instant parser (no space separators, no "Z" encoding differences).
func TestServerTimeSerializationIsInstantParseable(t *testing.T) {
	now := time.Date(2026, 8, 11, 7, 30, 0, 123456789, time.UTC)
	encoded := now.Format(time.RFC3339Nano)
	// Kotlin uses java.time.Instant.parse, which accepts RFC3339 with 'T',
	// seconds, and optional fractional seconds.
	if len(encoded) < len("2026-08-11T07:30:00") {
		t.Fatalf("encoded server_time too short: %q", encoded)
	}
	if !strings.Contains(encoded, "T") || strings.Contains(encoded, " ") {
		t.Fatalf("server_time must use RFC3339 'T' and never a space: %q", encoded)
	}
	if _, err := time.Parse(time.RFC3339Nano, encoded); err != nil {
		t.Fatalf("encoding did not round-trip: %v", err)
	}
}

func TestHandleCheckinReturnsServiceUnavailableWhenUpdateFails(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret-key")
	deviceID := uuid.MustParse("c64ec066-3df5-4082-8bb9-8a016a4772f1")
	studentID := uuid.New()
	validToken := security.GenerateDeviceToken(deviceID.String(), "test-secret-key")

	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = studentID
			return nil
		},
		ExecFunc: func(context.Context, string, ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "database unavailable"}
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.Header.Set("X-Device-ID", validToken)
	req.RemoteAddr = "1.2.3.4:12345"
	w := httptest.NewRecorder()

	HandleCheckin(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", w.Code)
	}
}

func TestHandleCheckinInvalidDeviceID(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.Header.Set("X-Device-ID", "not-a-valid-token")
	req.RemoteAddr = "1.2.3.4:12345"
	w := httptest.NewRecorder()

	HandleCheckin(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", w.Code)
	}
}

func TestHandleCheckinDeviceNotFound(t *testing.T) {
	_ = os.Setenv("SECRET_KEY", "test-secret-key")
	validToken := security.GenerateDeviceToken("c64ec066-3df5-4082-8bb9-8a016a4772f1", "test-secret-key")

	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			// A genuinely unknown (or removed) device yields no rows.
			return pgx.ErrNoRows
		},
	}
	db.Pool = mock

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.Header.Set("X-Device-ID", validToken)
	req.RemoteAddr = "1.2.3.4:12345"
	w := httptest.NewRecorder()

	HandleCheckin(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", w.Code)
	}
}
