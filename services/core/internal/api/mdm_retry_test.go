package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRetryIOSBootstrapRetriesOnlyTransientEnqueueErrors(t *testing.T) {
	oldWait := waitForMDMRetry
	defer func() { waitForMDMRetry = oldWait }()

	var delays []time.Duration
	waitForMDMRetry = func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}
	origBootstrap := retryBootstrapFunc
	defer func() { retryBootstrapFunc = origBootstrap }()

	failures := 2
	retryBootstrapFunc = func(context.Context, uuid.UUID, string) error {
		if failures > 0 {
			failures--
			return errTransientNanoEnqueue
		}
		return nil
	}

	if err := retryIOSBootstrap(context.Background(), uuid.New(), "enrollment"); err != nil {
		t.Fatalf("retry returned error: %v", err)
	}
	wantDelays := []time.Duration{0, 2 * time.Second, 10 * time.Second}
	if len(delays) != len(wantDelays) {
		t.Fatalf("delays = %v, want %v", delays, wantDelays)
	}
	for i := range wantDelays {
		if delays[i] != wantDelays[i] {
			t.Fatalf("delay %d = %s, want %s", i, delays[i], wantDelays[i])
		}
	}
}

func TestRetryIOSBootstrapStopsOnPermanentError(t *testing.T) {
	oldWait := waitForMDMRetry
	defer func() { waitForMDMRetry = oldWait }()
	waitForMDMRetry = func(_ context.Context, _ time.Duration) error { return nil }

	origBootstrap := retryBootstrapFunc
	defer func() { retryBootstrapFunc = origBootstrap }()
	permanent := errors.New("profile build failed")
	attempts := 0
	retryBootstrapFunc = func(context.Context, uuid.UUID, string) error {
		attempts++
		return permanent
	}

	if err := retryIOSBootstrap(context.Background(), uuid.New(), "enrollment"); !errors.Is(err, permanent) {
		t.Fatalf("retry error = %v, want permanent error", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}
