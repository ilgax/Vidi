package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestDeviceAuthAuthorizationPolicy pins the DNS authorization contract:
// only genuinely removed devices are rejected. offline, silent, VPN-suspected
// and ordinary active devices all keep their signed DoH authorization.
func TestDeviceAuthAuthorizationPolicy(t *testing.T) {
	cases := []struct {
		name     string
		lookup   bool
		wantAuth bool
	}{
		{name: "active device is authorized", lookup: true, wantAuth: true},
		{name: "silent device is authorized", lookup: true, wantAuth: true},
		{name: "offline device is authorized", lookup: true, wantAuth: true},
		{name: "vpn_suspected device is authorized", lookup: true, wantAuth: true},
		{name: "removed device is rejected", lookup: false, wantAuth: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deviceAuthMu.Lock()
			deviceAuthCache = make(map[string]deviceAuthEntry)
			deviceAuthMu.Unlock()

			if got := deviceAuthorizedVia(context.Background(), "c64ec066-3df5-4082-8bb9-8a016a4772f1",
				func(_ context.Context, _ string) (bool, error) { return tc.lookup, nil }); got != tc.wantAuth {
				t.Fatalf("deviceAuthorizedVia() = %v, want %v", got, tc.wantAuth)
			}
		})
	}
}

// TestDeviceAuthAuthorizationSQLKeepsOnlyRemovedRejected pins the exact
// database predicate: the WHERE clause must authorize every non-removed
// state. A regression to status='active'-style patterns would break offline
// and silent devices.
func TestDeviceAuthAuthorizationSQLKeepsOnlyRemovedRejected(t *testing.T) {
	for _, needle := range []string{
		"status <> 'removed'",
		"WHERE id = $1 AND status <> 'removed'",
	} {
		if !strings.Contains(deviceAuthSQL, needle) {
			t.Fatalf("deviceAuthSQL %q must contain %q", deviceAuthSQL, needle)
		}
	}
	if strings.Contains(deviceAuthSQL, "status = 'active'") {
		t.Fatalf("deviceAuthSQL must not require active status: %q", deviceAuthSQL)
	}
}

// TestDeviceAuthLookupErrorFailsClosed verifies a DB error rejects the query
// (fail-closed) rather than authorizing.
func TestDeviceAuthLookupErrorFailsClosed(t *testing.T) {
	deviceAuthMu.Lock()
	deviceAuthCache = make(map[string]deviceAuthEntry)
	deviceAuthMu.Unlock()

	if deviceAuthorizedVia(context.Background(), "c64ec066-3df5-4082-8bb9-8a016a4772f1",
		func(_ context.Context, _ string) (bool, error) {
			return false, errors.New("db down")
		}) {
		t.Fatal("authorization must fail closed on lookup errors")
	}
}

// TestDeviceAuthCacheTTL verifies the 30-second cache still applies.
func TestDeviceAuthCacheTTL(t *testing.T) {
	deviceAuthMu.Lock()
	deviceAuthCache = make(map[string]deviceAuthEntry)
	deviceAuthMu.Unlock()

	calls := 0
	f := func(_ context.Context, _ string) (bool, error) {
		calls++
		return true, nil
	}
	id := "c64ec066-3df5-4082-8bb9-8a016a4772f1"
	if !deviceAuthorizedVia(context.Background(), id, f) {
		t.Fatal("expected first lookup to authorize")
	}
	if !deviceAuthorizedVia(context.Background(), id, f) {
		t.Fatal("expected cached authorization")
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 lookup call, got %d", calls)
	}
}
