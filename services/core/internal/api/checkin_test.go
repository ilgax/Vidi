package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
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
			return &SimpleError{msg: "no rows in result set"}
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
