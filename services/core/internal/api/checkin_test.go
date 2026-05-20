package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"core/internal/db"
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

func TestHandleCheckinInvalidDeviceID(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.Header.Set("X-Device-ID", "not-a-uuid")
	req.RemoteAddr = "1.2.3.4:12345"
	w := httptest.NewRecorder()

	HandleCheckin(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleCheckinDeviceNotFound(t *testing.T) {
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return &SimpleError{msg: "no rows in result set"}
		},
	}
	db.Pool = mock

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin", bodyFromString(`{}`))
	req.Header.Set("X-Device-ID", "c64ec066-3df5-4082-8bb9-8a016a4772f1")
	req.RemoteAddr = "1.2.3.4:12345"
	w := httptest.NewRecorder()

	HandleCheckin(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", w.Code)
	}
}
