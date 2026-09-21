package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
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

// Production startup cannot be downgraded by a rollout switch: missing CA
// trust must fail closed.
func TestProductionAuthFailsClosedWithoutTrustInfrastructure(t *testing.T) {
	if _, err := os.Stat("/run/relay-auth/ca.pem"); err == nil {
		t.Skip("host provides Relay trust; the failure path is not exercisable")
	}
	if _, _, err := productionAuth(context.Background()); err == nil {
		t.Fatal("production authentication must fail without CA trust")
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
