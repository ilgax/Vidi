package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMonitorDoesNotClaimForwardingHealth(t *testing.T) {
	for path, status := range map[string]int{"/livez": 200, "/readyz": 503, "/metrics": 200, "/": 404} {
		recorder := httptest.NewRecorder()
		monitor().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != status {
			t.Errorf("%s: status %d", path, recorder.Code)
		}
	}
}

func TestMonitorDoesNotReflectSecretsOrAcceptConnect(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodConnect, http.MethodPost} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/secret-path?secret-query", strings.NewReader("secret-body"))
		request.Header.Set("Proxy-Authorization", "secret-header")
		monitor().ServeHTTP(recorder, request)
		if recorder.Code < 400 || strings.Contains(recorder.Body.String(), "secret") {
			t.Fatal("monitor accepted traffic or reflected request data")
		}
	}
}
