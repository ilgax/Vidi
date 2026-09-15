package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func resetCredentialTestState(t *testing.T) {
	old, pre, device, lookup, persist := urlCredentialState, dohV2PreDBLimiter, dohLimiter, lookupURLCredential, persistURLCredentialUse
	urlCredentialState = newCredentialState()
	dohV2PreDBLimiter = newTokenBucketLimiter(100000, 100000)
	dohLimiter = newTokenBucketLimiter(100000, 100000)
	t.Cleanup(func() {
		urlCredentialState = old
		dohV2PreDBLimiter = pre
		dohLimiter = device
		lookupURLCredential = lookup
		persistURLCredentialUse = persist
	})
}

func TestURLCredentialCacheAndSamplerConcurrency(t *testing.T) {
	resetCredentialTestState(t)
	var reads, writes atomic.Int32
	key := credentialCacheKey{id: "device", digest: sha256.Sum256([]byte("token"))}
	lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { reads.Add(1); return key.digest[:], true, nil }
	persistURLCredentialUse = func(context.Context, string, []byte) (bool, error) { writes.Add(1); return true, nil }
	var wg sync.WaitGroup
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := urlCredentialState.authenticate(context.Background(), key); err != nil {
				t.Error(err)
			}
			urlCredentialState.observe(context.Background(), key)
		}()
	}
	wg.Wait()
	if reads.Load() != 1 || writes.Load() != 1 {
		t.Fatalf("read/write storm: %d/%d", reads.Load(), writes.Load())
	}
}

func TestURLCredentialCacheExpiryRotationAndFailures(t *testing.T) {
	resetCredentialTestState(t)
	now := time.Now()
	urlCredentialState.now = func() time.Time { return now }
	key := credentialCacheKey{id: "device", digest: sha256.Sum256([]byte("old"))}
	rotated := credentialCacheKey{id: key.id, digest: sha256.Sum256([]byte("new"))}
	stored := key.digest
	active := true
	var backend error
	reads := 0
	lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { reads++; return stored[:], active, backend }
	auth := func(k credentialCacheKey) error { return urlCredentialState.authenticate(context.Background(), k) }
	first, second := auth(key), auth(key)
	if first != nil || second != nil || reads != 1 {
		t.Fatal("cache miss")
	}
	first, second = auth(rotated), auth(rotated)
	if !errors.Is(first, errAuthInvalidToken) || !errors.Is(second, errAuthInvalidToken) || reads != 3 {
		t.Fatal("negative auth cached")
	}
	stored = rotated.digest
	if auth(rotated) != nil {
		t.Fatal("new credential not immediately usable")
	}
	if auth(key) != nil {
		t.Fatal("old positive entry unexpectedly absent")
	}
	now = now.Add(credentialAuthTTL)
	if !errors.Is(auth(key), errAuthInvalidToken) {
		t.Fatal("rotation exceeded TTL")
	}
	if auth(rotated) != nil {
		t.Fatal("rotation failed")
	}
	active = false
	now = now.Add(credentialAuthTTL)
	if !errors.Is(auth(rotated), errAuthDeviceRejected) {
		t.Fatal("removal exceeded TTL")
	}
	active = true
	backend = errors.New("backend")
	for range 2 {
		if !errors.Is(auth(rotated), errAuthBackend) {
			t.Fatal("backend failure lost")
		}
	}
	backend = nil
	if auth(rotated) != nil {
		t.Fatal("backend error cached")
	}
}

func TestURLCredentialStateBoundsAndSamplingRetry(t *testing.T) {
	resetCredentialTestState(t)
	now := time.Now()
	urlCredentialState.now = func() time.Time { return now }
	key := credentialCacheKey{id: "device", digest: sha256.Sum256(nil)}
	for i := range credentialStateLimit {
		k := credentialCacheKey{id: key.id, digest: sha256.Sum256([]byte(string(rune(i))))}
		urlCredentialState.positive[k] = now.Add(credentialAuthTTL)
		urlCredentialState.used[k] = credentialUseSample{next: now.Add(credentialUseInterval)}
	}
	lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { return key.digest[:], true, nil }
	if err := urlCredentialState.authenticate(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	writes := 0
	fail := true
	persistURLCredentialUse = func(context.Context, string, []byte) (bool, error) {
		writes++
		if fail {
			return false, errors.New("temporary")
		}
		return true, nil
	}
	urlCredentialState.observe(context.Background(), key)
	if len(urlCredentialState.positive) > credentialStateLimit || len(urlCredentialState.used) > credentialStateLimit || writes != 0 {
		t.Fatal("state bound exceeded")
	}
	now = now.Add(credentialUseInterval)
	urlCredentialState.observe(context.Background(), key)
	urlCredentialState.observe(context.Background(), key)
	if writes != 1 {
		t.Fatal("failure retry storm")
	}
	now = now.Add(10 * time.Second)
	fail = false
	urlCredentialState.observe(context.Background(), key)
	for range 100 {
		urlCredentialState.observe(context.Background(), key)
	}
	if writes != 2 {
		t.Fatal("writes not sampled")
	}
	now = now.Add(credentialUseInterval)
	urlCredentialState.observe(context.Background(), key)
	if writes != 3 {
		t.Fatal("sample never renewed")
	}
	if err := urlCredentialState.authenticate(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	if len(urlCredentialState.positive) != 1 || len(urlCredentialState.used) != 1 {
		t.Fatal("expired state not pruned")
	}
}

func TestURLCredentialPreDBLimiter(t *testing.T) {
	resetCredentialTestState(t)
	// Default burst permits a large school NAT to start queries together.
	dohV2PreDBLimiter = newTokenBucketLimiter(0, 2000)
	secret := strings.Repeat("A", 43)
	hash := sha256.Sum256([]byte(secret))
	reads := 0
	lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { reads++; return hash[:], true, nil }
	request := func(path string) error {
		_, err := authenticateURLCredential(httptest.NewRequest("GET", path, nil))
		return err
	}
	if !errors.Is(request("/dns-query/bad/secret"), errAuthInvalidToken) || reads != 0 {
		t.Fatal("malformed path reached DB")
	}
	path := "/dns-query/dcb2d0a0-1c09-40d8-a712-15fafaa9ca0c/" + secret
	for range 2000 {
		if request(path) != nil {
			t.Fatal("NAT burst rejected")
		}
	}
	// A fresh valid-looking ID cannot force a lookup after source exhaustion.
	if !errors.Is(request(strings.Replace(path, "dcb2d0a0", "aaaaaaaa", 1)), errAuthRateLimit) || reads != 1 {
		t.Fatal("source limit failed before PostgreSQL")
	}
}

func TestURLCredentialRotationSamplesGenerationsIndependently(t *testing.T) {
	resetCredentialTestState(t)
	ctx := context.Background()
	now := time.Now()
	urlCredentialState.now = func() time.Time { return now }
	a := credentialCacheKey{id: "device", digest: sha256.Sum256([]byte("A"))}
	b := credentialCacheKey{id: a.id, digest: sha256.Sum256([]byte("B"))}
	stored := a.digest
	var aWrites, bWrites, evidence atomic.Int32
	lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { return stored[:], true, nil }
	persistURLCredentialUse = func(_ context.Context, _ string, hash []byte) (bool, error) {
		if string(hash) == string(a.digest[:]) {
			aWrites.Add(1)
		} else {
			bWrites.Add(1)
		}
		if string(hash) != string(stored[:]) {
			return false, nil
		}
		if stored == a.digest {
			evidence.Store(1)
		} else {
			evidence.Store(2)
		}
		return true, nil
	}
	request := func(key credentialCacheKey) {
		if err := urlCredentialState.authenticate(ctx, key); err != nil {
			t.Error(err)
			return
		}
		urlCredentialState.observe(ctx, key)
	}
	request(a)
	for range 100 {
		request(a)
	}
	if aWrites.Load() != 1 {
		t.Fatal("same generation was not sampled")
	}
	// Refresh A's auth just before its five-minute observation becomes due.
	// Rotation then leaves A cached while an actual observation retry is due.
	now = now.Add(credentialUseInterval - time.Second)
	request(a)
	stored = b.digest
	var wg sync.WaitGroup
	for range 200 {
		wg.Add(1)
		go func() { defer wg.Done(); request(b) }()
	}
	wg.Wait()
	if bWrites.Load() != 1 || evidence.Load() != 2 {
		t.Fatal("B did not persist exactly once immediately after rotation")
	}
	now = now.Add(time.Second)
	request(a)
	if aWrites.Load() != 2 || evidence.Load() != 2 {
		t.Fatal("stale A overwrote B evidence")
	}
	if next := urlCredentialState.used[a].next; !next.Equal(now.Add(credentialUseRetryInterval)) {
		t.Fatal("zero-row update claimed a five-minute success")
	}
	bSample := urlCredentialState.used[b]
	for range 100 {
		request(a)
		request(b)
	}
	if aWrites.Load() != 2 || bWrites.Load() != 1 || urlCredentialState.used[b] != bSample {
		t.Fatal("stale observation caused a storm or changed B sampling")
	}
	now = now.Add(credentialUseRetryInterval)
	request(a)
	if aWrites.Load() != 3 || evidence.Load() != 2 {
		t.Fatal("stale backoff did not retry safely")
	}
	now = now.Add(credentialAuthTTL)
	if err := urlCredentialState.authenticate(ctx, a); !errors.Is(err, errAuthInvalidToken) {
		t.Fatal("old credential outlived auth TTL")
	}
}

func TestURLCredentialZeroRowObservationDoesNotSuppressNewGeneration(t *testing.T) {
	for _, reason := range []string{"stale verifier", "removed device"} {
		t.Run(reason, func(t *testing.T) {
			resetCredentialTestState(t)
			now := time.Now()
			urlCredentialState.now = func() time.Time { return now }
			a := credentialCacheKey{id: "device", digest: sha256.Sum256([]byte("A"))}
			b := credentialCacheKey{id: a.id, digest: sha256.Sum256([]byte("B"))}
			lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { return a.digest[:], true, nil }
			if err := urlCredentialState.authenticate(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			attempts := 0
			persistURLCredentialUse = func(context.Context, string, []byte) (bool, error) { attempts++; return false, nil }
			for range 100 {
				urlCredentialState.observe(context.Background(), a)
			}
			if attempts != 1 || !urlCredentialState.used[a].next.Equal(now.Add(credentialUseRetryInterval)) {
				t.Fatal("zero rows must back off briefly")
			}
			if reason == "stale verifier" {
				lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { return b.digest[:], true, nil }
				persistURLCredentialUse = func(context.Context, string, []byte) (bool, error) { attempts++; return true, nil }
				if err := urlCredentialState.authenticate(context.Background(), b); err != nil {
					t.Fatal(err)
				}
				urlCredentialState.observe(context.Background(), b)
				if attempts != 2 || !urlCredentialState.used[b].next.Equal(now.Add(credentialUseInterval)) {
					t.Fatal("A zero-row backoff suppressed B")
				}
			} else {
				lookupURLCredential = func(context.Context, string) ([]byte, bool, error) { return nil, false, nil }
				now = now.Add(credentialAuthTTL)
				if err := urlCredentialState.authenticate(context.Background(), a); !errors.Is(err, errAuthDeviceRejected) {
					t.Fatal("removed device outlived cache")
				}
			}
		})
	}
}
