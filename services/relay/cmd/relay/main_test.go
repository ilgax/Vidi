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
	for path, status := range map[string]int{"/livez": 200, "/readyz": 503, "/upstreamz": 503, "/servingz": 503, "/metrics": 200, "/": 404} {
		recorder := httptest.NewRecorder()
		monitor(nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != status {
			t.Errorf("%s: status %d", path, recorder.Code)
		}
	}
}

func TestRelayTLSPrefersGenerationPointer(t *testing.T) {
	root := t.TempDir()
	if cert, key := relayTLSFiles(root); cert != root+"/fullchain.pem" || key != root+"/privkey.pem" {
		t.Fatalf("flat fallback: %s %s", cert, key)
	}
	current := root + "/current"
	if err := os.Mkdir(current, 0o750); err != nil {
		t.Fatal(err)
	}
	if cert, key := relayTLSFiles(root); cert != current+"/fullchain.pem" || key != current+"/privkey.pem" {
		t.Fatalf("generation pointer: %s %s", cert, key)
	}
	// A dangling pointer still selects the generation path so startup fails
	// visibly instead of silently serving the stale flat pair.
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+"/missing-generation", current); err != nil {
		t.Fatal(err)
	}
	if cert, _ := relayTLSFiles(root); cert != current+"/fullchain.pem" {
		t.Fatalf("dangling pointer fell back: %s", cert)
	}
}

// Production startup cannot be downgraded by a rollout switch: missing CA
// trust must fail closed.
func TestProductionAuthFailsClosedWithoutTrustInfrastructure(t *testing.T) {
	if _, err := os.Stat("/run/relay-auth/ca.pem"); err == nil {
		t.Skip("host provides Relay trust; the failure path is not exercisable")
	}
	if _, _, err := productionAuth(context.Background(), nil); err == nil {
		t.Fatal("production authentication must fail without CA trust")
	}
}

func TestMonitorDoesNotReflectSecretsOrAcceptConnect(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodConnect, http.MethodPost} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/secret-path?secret-query", strings.NewReader("secret-body"))
		request.Header.Set("Proxy-Authorization", "secret-header")
		monitor(nil).ServeHTTP(recorder, request)
		if recorder.Code < 400 || strings.Contains(recorder.Body.String(), "secret") {
			t.Fatal("monitor accepted traffic or reflected request data")
		}
	}
}
