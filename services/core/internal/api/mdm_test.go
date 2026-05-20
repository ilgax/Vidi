package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestHandleMdmEventMissingKey(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(`{}`))
	w := httptest.NewRecorder()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", w.Code)
	}
}

func TestHandleMdmEventAuthPassed(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event?key=secret", bodyFromString(`{"topic":"mdm.Authenticate","enrollment_id":"test-udid"}`))
	w := httptest.NewRecorder()

	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return &SimpleError{msg: "no rows"}
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
}

func TestHandleMdmEventEmptyEnrollmentID(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = ""
	defer func() { nanomdmWebhookKey = oldKey }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(`{"topic":"mdm.Connect","enrollment_id":""}`))
	w := httptest.NewRecorder()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200 for empty enrollment_id, got %d", w.Code)
	}
}

func TestHandleMdmEventUnknownTopic(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = ""
	defer func() { nanomdmWebhookKey = oldKey }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(`{"topic":"mdm.Unknown","enrollment_id":"test-udid"}`))
	w := httptest.NewRecorder()

	mock := &MockDB{}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200 for unknown topic, got %d", w.Code)
	}
}

func TestHandleInternalDeviceLockInvalidID(t *testing.T) {
	r := chi.NewRouter()
	r.Post("/internal/device/{id}/lock", HandleInternalDeviceLock)

	req := httptest.NewRequest(http.MethodPost, "/internal/device/not-a-uuid/lock", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleInternalDeviceLockDeviceNotFound(t *testing.T) {
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return &SimpleError{msg: "no rows"}
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	oldAPIURL := nanomdmApiUrl
	nanomdmApiUrl = "http://127.0.0.1:9999"
	defer func() { nanomdmApiUrl = oldAPIURL }()
	_ = os.Setenv("NANOMDM_API_KEY", "test-key")
	defer func() { _ = os.Unsetenv("NANOMDM_API_KEY") }()
	nanomdmApiKey = "test-key"

	r := chi.NewRouter()
	r.Post("/internal/device/{id}/lock", HandleInternalDeviceLock)

	deviceID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/internal/device/"+deviceID.String()+"/lock", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", w.Code)
	}
}

func TestHandleInternalDeviceUnlockInvalidID(t *testing.T) {
	r := chi.NewRouter()
	r.Post("/internal/device/{id}/unlock", HandleInternalDeviceUnlock)

	req := httptest.NewRequest(http.MethodPost, "/internal/device/not-a-uuid/unlock", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleInternalDeviceUnlockDeviceNotFound(t *testing.T) {
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return &SimpleError{msg: "no rows"}
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	r := chi.NewRouter()
	r.Post("/internal/device/{id}/unlock", HandleInternalDeviceUnlock)

	deviceID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/internal/device/"+deviceID.String()+"/unlock", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200 when device not found, got %d", w.Code)
	}
}
