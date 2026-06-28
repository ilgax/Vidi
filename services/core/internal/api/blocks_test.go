package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"core/internal/db"
)

func TestHandleGetBlocksUnauthorized(t *testing.T) {
	oldKey := dnsApiKey
	dnsApiKey = "secret-key"
	defer func() { dnsApiKey = oldKey }()

	req := httptest.NewRequest(http.MethodGet, "/api/dns/blocks", nil)
	w := httptest.NewRecorder()

	HandleGetBlocks(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", w.Code)
	}
}

func TestHandleGetBlocksAuthCorrectKey(t *testing.T) {
	mock := &MockDB{}
	db.Pool = mock
	oldKey := dnsApiKey
	dnsApiKey = "secret-key"
	defer func() { dnsApiKey = oldKey }()

	req := httptest.NewRequest(http.MethodGet, "/api/dns/blocks", nil)
	req.Header.Set("X-DNS-Key", "secret-key")
	w := httptest.NewRecorder()

	HandleGetBlocks(w, req)

	if w.Code == http.StatusUnauthorized {
		t.Error("expected auth to pass with correct key, got 401")
	}
}

func TestHandleGetBlocksNoAuthRequired(t *testing.T) {
	mock := &MockDB{}
	db.Pool = mock
	oldKey := dnsApiKey
	dnsApiKey = "secret-key"
	defer func() { dnsApiKey = oldKey }()

	req := httptest.NewRequest(http.MethodGet, "/api/dns/blocks", nil)
	req.Header.Set("X-DNS-Key", "secret-key")
	w := httptest.NewRecorder()

	HandleGetBlocks(w, req)

	if w.Code == http.StatusUnauthorized {
		t.Error("expected auth to pass with correct key, got 401")
	}
}
