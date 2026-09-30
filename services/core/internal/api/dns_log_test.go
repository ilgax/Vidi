package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestTryAutoEnrollConsumesTokenAndCreatesDeviceAtomically(t *testing.T) {
	deviceID := uuid.New()
	studentID := uuid.New()
	queryCalls := 0
	execCalls := 0
	mock := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			queryCalls++
			for _, required := range []string{
				"WITH eligible AS",
				"FOR UPDATE",
				"INSERT INTO devices",
				"UPDATE enrollment_tokens",
				"SELECT student_id FROM consumed",
			} {
				if !strings.Contains(sql, required) {
					t.Errorf("atomic auto-enroll query missing %q", required)
				}
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = studentID
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCalls++
			return pgconn.CommandTag{}, nil
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	gotStudentID, err := tryAutoEnroll(context.Background(), deviceID)
	if err != nil || gotStudentID != studentID {
		t.Fatalf("tryAutoEnroll() = (%s, %v), want (%s, nil)", gotStudentID, err, studentID)
	}
	if queryCalls != 1 || execCalls != 0 {
		t.Fatalf("expected one atomic query and no separate exec, got queries=%d execs=%d", queryCalls, execCalls)
	}
}

func TestInsertDnsLogReturnsMatchingStoredReceipt(t *testing.T) {
	deviceID := uuid.New()
	queriedAt := time.Now().UTC()
	mock := &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(_ ...any) error { return pgx.ErrNoRows },
			func(dest ...any) error {
				*dest[0].(*int) = 42
				*dest[1].(*uuid.UUID) = deviceID
				*dest[2].(*string) = "example.com"
				*dest[3].(*bool) = true
				*dest[4].(*time.Time) = queriedAt
				return nil
			},
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	logID, storedAt, created, err := insertDnsLog(
		context.Background(),
		"message-1",
		deviceID,
		"example.com",
		true,
		queriedAt.Add(time.Second),
	)
	if err != nil {
		t.Fatal(err)
	}
	if created || logID != 42 || !storedAt.Equal(queriedAt) {
		t.Fatalf("receipt = (%d, %s, %t), want (42, %s, false)", logID, storedAt, created, queriedAt)
	}
}

func TestInsertDnsLogRejectsMessageIDReuseWithDifferentPayload(t *testing.T) {
	deviceID := uuid.New()
	mock := &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(_ ...any) error { return pgx.ErrNoRows },
			func(dest ...any) error {
				*dest[0].(*int) = 42
				*dest[1].(*uuid.UUID) = deviceID
				*dest[2].(*string) = "other.example"
				*dest[3].(*bool) = false
				*dest[4].(*time.Time) = time.Now().UTC()
				return nil
			},
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	_, _, _, err := insertDnsLog(
		context.Background(),
		"message-1",
		deviceID,
		"example.com",
		false,
		time.Now().UTC(),
	)
	if !errors.Is(err, errPermanentDnsLog) {
		t.Fatalf("error = %v, want permanent rejection", err)
	}
}

func TestHandleDnsLog_Success(t *testing.T) {
	mock := &MockDB{}
	db.Pool = mock
	oldKey := dnsApiKey
	dnsApiKey = "secret-key"
	defer func() { dnsApiKey = oldKey }()

	reqBody := DnsLogRequest{
		DeviceID: "c64ec066-3df5-4082-8bb9-8a016a4772f1",
		Domain:   "google.com",
		Blocked:  false,
		IP:       "1.2.3.4",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/dns/log", bodyFromString(string(body)))
	req.Header.Set("X-DNS-Key", "secret-key")
	w := httptest.NewRecorder()

	HandleDnsLog(w, req)

	if w.Code != http.StatusCreated {
		t.Errorf("expected status 201, got %d", w.Code)
	}
}

func TestHandleDnsLog_InvalidDeviceID(t *testing.T) {
	mock := &MockDB{}
	db.Pool = mock
	oldKey := dnsApiKey
	dnsApiKey = "secret-key"
	defer func() { dnsApiKey = oldKey }()

	reqBody := DnsLogRequest{
		DeviceID: "not-a-uuid",
		Domain:   "google.com",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/dns/log", bodyFromString(string(body)))
	req.Header.Set("X-DNS-Key", "secret-key")
	w := httptest.NewRecorder()

	HandleDnsLog(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleDnsLog_Unauthorized(t *testing.T) {
	oldKey := dnsApiKey
	dnsApiKey = "secret"
	defer func() { dnsApiKey = oldKey }()

	reqBody := DnsLogRequest{
		DeviceID: "c64ec066-3df5-4082-8bb9-8a016a4772f1",
		Domain:   "google.com",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/dns/log", bodyFromString(string(body)))
	// No header
	w := httptest.NewRecorder()

	HandleDnsLog(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", w.Code)
	}
}

func TestHandleHealth(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		PingFunc: func(_ context.Context) error { return nil },
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "information_schema.columns") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = true
					return nil
				}}
			}
			return &MockRow{}
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()

	HandleHealth(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
	if w.Body.String() != "ok" {
		t.Errorf("expected body 'ok', got %q", w.Body.String())
	}
}
