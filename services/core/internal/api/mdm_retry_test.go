package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRetryWebClipInstallationRetriesOnlyTransientEnqueueErrors(t *testing.T) {
	oldWait := waitForWebClipRetry
	oldEnsure := ensureWebClipInstalledFunc
	defer func() {
		waitForWebClipRetry = oldWait
		ensureWebClipInstalledFunc = oldEnsure
	}()

	var delays []time.Duration
	waitForWebClipRetry = func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}
	attempts := 0
	ensureWebClipInstalledFunc = func(context.Context, uuid.UUID, string) error {
		attempts++
		if attempts < 3 {
			return errTransientNanoEnqueue
		}
		return nil
	}

	if err := retryWebClipInstallation(context.Background(), uuid.New(), "enrollment"); err != nil {
		t.Fatalf("retry returned error: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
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

func TestRetryWebClipInstallationStopsOnPermanentError(t *testing.T) {
	oldWait := waitForWebClipRetry
	oldEnsure := ensureWebClipInstalledFunc
	defer func() {
		waitForWebClipRetry = oldWait
		ensureWebClipInstalledFunc = oldEnsure
	}()

	attempts := 0
	waitForWebClipRetry = func(_ context.Context, _ time.Duration) error { return nil }
	permanent := errors.New("profile build failed")
	ensureWebClipInstalledFunc = func(context.Context, uuid.UUID, string) error {
		attempts++
		return permanent
	}

	if err := retryWebClipInstallation(context.Background(), uuid.New(), "enrollment"); !errors.Is(err, permanent) {
		t.Fatalf("retry error = %v, want permanent error", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}
