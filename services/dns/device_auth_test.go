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

			got, err := deviceAuthorizedVia(context.Background(), "c64ec066-3df5-4082-8bb9-8a016a4772f1",
				func(_ context.Context, _ string) (bool, error) { return tc.lookup, nil })
			if err != nil {
				t.Fatalf("deviceAuthorizedVia() unexpected error: %v", err)
			}
			if got != tc.wantAuth {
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

// TestDeviceAuthBackendErrorFailsClosed verifies a DB error surfaces as an
// error (never silently authorized, never encoded as plain unauthorized).
func TestDeviceAuthBackendErrorFailsClosed(t *testing.T) {
	deviceAuthMu.Lock()
	deviceAuthCache = make(map[string]deviceAuthEntry)
	deviceAuthMu.Unlock()

	_, err := deviceAuthorizedVia(context.Background(), "c64ec066-3df5-4082-8bb9-8a016a4772f1",
		func(_ context.Context, _ string) (bool, error) {
			return false, errors.New("db down")
		})
	if err == nil {
		t.Fatal("authorization must surface the backend error, not swallow it")
	}
}

// TestDeviceAuthBackendErrorNotCached pins that a failed lookup never
// poisons the authorization cache: the next call performs a fresh lookup.
func TestDeviceAuthBackendErrorNotCached(t *testing.T) {
	deviceAuthMu.Lock()
	deviceAuthCache = make(map[string]deviceAuthEntry)
	deviceAuthMu.Unlock()

	calls := 0
	f := func(_ context.Context, _ string) (bool, error) {
		calls++
		if calls == 1 {
			return false, errors.New("db down")
		}
		return true, nil
	}
	id := "c64ec066-3df5-4082-8bb9-8a016a4772f1"

	if _, err := deviceAuthorizedVia(context.Background(), id, f); err == nil {
		t.Fatal("first lookup must report the backend error")
	}
	// A cached-as-unauthorized would skip the second lookup and stay dead.
	authorized, err := deviceAuthorizedVia(context.Background(), id, f)
	if err != nil {
		t.Fatalf("second lookup must recover: %v", err)
	}
	if !authorized {
		t.Fatal("device must be authorized after the backend recovers")
	}
	if calls != 2 {
		t.Fatalf("expected exactly 2 lookups (no poisoned cache), got %d", calls)
	}
}

// TestDeviceAuthCacheTTL verifies the 30-second cache still applies for
// successful/negative lookups.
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
	if got, err := deviceAuthorizedVia(context.Background(), id, f); err != nil || !got {
		t.Fatal("expected first lookup to authorize")
	}
	if got, err := deviceAuthorizedVia(context.Background(), id, f); err != nil || !got {
		t.Fatal("expected cached authorization")
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 lookup call, got %d", calls)
	}
}
