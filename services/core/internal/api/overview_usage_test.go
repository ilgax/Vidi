package api

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestOverviewUsageFreshnessAndThrottle(t *testing.T) {
	now := time.Now().UTC()
	fresh, stale, boundary := now.Add(-time.Minute), now.Add(-6*time.Minute), now.Add(-5*time.Minute)
	for _, tc := range []struct {
		name                string
		captured, requested *time.Time
		pending, want       bool
	}{
		{name: "fresh", captured: &fresh},
		{name: "five minute boundary", captured: &boundary},
		{name: "stale", captured: &stale, requested: &stale, want: true},
		{name: "missing", want: true},
		{name: "pending offline device", pending: true},
		{name: "recent failed or permission denied attempt", requested: &fresh},
		{name: "expired throttle", requested: &stale, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			pool := &MockDB{
				QueryRowFunc: func(_ context.Context, _ string, args ...any) pgx.Row {
					return &MockRow{ScanFunc: func(dest ...any) error {
						if len(dest) == 1 {
							token := "test-token"
							*dest[0].(**string) = &token
						} else {
							*dest[0].(**time.Time) = tc.captured
							*dest[1].(**time.Time) = tc.requested
							*dest[2].(*bool) = tc.pending
						}
						return nil
					}}
				},
				ExecFunc: func(context.Context, string, ...any) (pgconn.CommandTag, error) {
					writes++
					return pgconn.NewCommandTag("INSERT 0 1"), nil
				},
			}
			delivery, pending, err := prepareOverviewUsageRefresh(withDBPool(context.Background(), pool), uuid.New(), uuid.New(), now)
			require.NoError(t, err)
			require.Equal(t, tc.want, delivery != nil)
			require.Equal(t, tc.want || tc.pending, pending)
			if tc.want {
				require.Equal(t, 2, writes)
			} else {
				require.Zero(t, writes)
			}
		})
	}
}

func TestOverviewUsagePushFailureIsIsolated(t *testing.T) {
	oldReady, oldSend := firebaseCommandReady, sendAndroidCommand
	t.Cleanup(func() { firebaseCommandReady, sendAndroidCommand = oldReady, oldSend })
	firebaseCommandReady = func() bool { return true }
	var calls atomic.Int32
	sendAndroidCommand = func(ctx context.Context, token string, payload map[string]string) error {
		calls.Add(1)
		require.Equal(t, map[string]string{"action": "checkin"}, payload)
		_, hasDeadline := ctx.Deadline()
		require.True(t, hasDeadline)
		if token == "failed" {
			return errors.New("FCM unavailable")
		}
		return nil
	}
	deliverOverviewUsageRefreshes([]overviewUsageDelivery{{token: "failed"}, {token: "ok"}, {}})
	require.EqualValues(t, 2, calls.Load())
	firebaseCommandReady = func() bool { return false }
	deliverOverviewUsageRefreshes([]overviewUsageDelivery{{token: "ok"}})
	require.EqualValues(t, 2, calls.Load())
}
