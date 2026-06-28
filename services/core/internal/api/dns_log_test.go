package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"core/internal/db"
)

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
	t.Parallel()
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
