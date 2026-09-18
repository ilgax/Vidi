package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"core/internal/db"
)

func TestSecureLockPlatformDuration(t *testing.T) {
	now := time.Now().UTC()
	for _, minutes := range []int{0, 15, 30, 60} {
		require.Equal(t, 9999, deviceLockUntil("android", &minutes, now).Year())
		if minutes > 0 {
			require.Equal(t, now.Add(time.Duration(minutes)*time.Minute), deviceLockUntil("ios", &minutes, now))
		}
	}
}

func testAndroidLockWithoutDelivery(t *testing.T, lock, missingToken bool) {
	t.Helper()
	old, oldReady := db.Pool, firebaseCommandReady
	t.Cleanup(func() { db.Pool, firebaseCommandReady = old, oldReady })
	firebaseCommandReady = func() bool { return false }
	device, student := uuid.New(), uuid.New()
	token := "test-registration"
	var push *string
	if !missingToken {
		push = &token
	}
	mutated := false
	db.Pool = &MockDB{
		ExecFunc: func(context.Context, string, ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("INSERT 1"), nil
		},
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "SELECT udid, platform, push_token"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "android-test"
					*dest[1].(*string) = "android"
					*dest[2].(**string) = push
					return nil
				}}
			case strings.Contains(sql, "SELECT platform, push_token"):
				return &MockRow{ScanFunc: func(dest ...any) error { *dest[0].(*string) = "android"; *dest[1].(**string) = push; return nil }}
			case strings.Contains(sql, "RETURNING lock_revision"):
				mutated = true
				if lock {
					require.Equal(t, 9999, args[0].(time.Time).Year())
				}
				return &MockRow{ScanFunc: lockRevisionScanFn(52)}
			default:
				return &MockRow{ScanFunc: deviceScanFn(device, student)}
			}
		},
	}
	request := withTeacher(chiCtxWithID(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"duration_mins":15}`)), "id", device.String()), teacherCtx{Role: "dev"})
	response := httptest.NewRecorder()
	if lock {
		HandleTeacherLockDevice(response, request)
	} else {
		HandleTeacherUnlockDevice(response, request)
	}
	require.True(t, mutated)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"command_delivery":"pending_reconciliation"`)
}

func TestAccessibilityHealthRequiresExplicitKnownState(t *testing.T) {
	device, student := uuid.New(), uuid.New()
	now := time.Now().UTC()
	for _, state := range []string{"", "unknown", "not_setup"} {
		require.Nil(t, accessibilityIncidentObservation(device, student, state, now, now))
	}
	require.Nil(t, accessibilityIncidentObservation(device, student, "disabled", now, now.Add(-24*time.Hour)))
	disabled := accessibilityIncidentObservation(device, student, "disabled", now, now)
	require.NotNil(t, disabled)
	require.True(t, disabled.Confirmed)
	require.True(t, disabled.Impacted)
	restored := accessibilityIncidentObservation(device, student, "enabled", now, now)
	require.True(t, restored.Healthy)
	policy := incidentCatalog["accessibility_disabled"]
	severity, attention := incidentDecision(policy, 0, true, true, 1)
	require.Equal(t, "critical", severity)
	require.True(t, attention)
	require.True(t, policy.Push)
	require.Equal(t, 0, policy.Stability)
	require.False(t, policy.Absence)
}

func TestSecureLockHealthCompatibilityAndValidation(t *testing.T) {
	health := healthyProtection()
	require.NoError(t, health.normalize())
	health.Accessibility = "disabled"
	health.SecureLock = &SecureLockHealth{AppliedRevision: 51, Active: true, ApplicationOverlayActive: true}
	require.NoError(t, health.normalize())
	require.Equal(t, "degraded", health.Overall)
	payload, err := json.Marshal(health)
	require.NoError(t, err)
	require.Contains(t, string(payload), `"applied_revision":51`)
	health.SecureLock.AccessibilityOverlayActive = true
	require.Error(t, health.normalize())
	health.SecureLock = nil
	health.Accessibility = "inferred_offline"
	require.Error(t, health.normalize())
}
