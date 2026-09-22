package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDeviceOperationEvidenceMappings(t *testing.T) {
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		kind, source, state, evidence string
		terminal                      bool
	}{
		{"screen_time", "pending", "waiting_for_device", "none", false},
		{"screen_time", "completed", "verified", "committed_snapshot", true},
		{"screen_time", "permission_denied", "rejected", "device_report", true},
		{"screen_time", "failed", "failed", "device_report", true},
		{"vpn_recovery", "received", "device_received", "device_receipt", false},
		{"vpn_recovery", "recovering", "verifying", "device_receipt", false},
		{"vpn_recovery", "succeeded", "verified", "device_report", true},
		{"vpn_recovery", "consent_required", "rejected", "device_report", true},
		{"dns_retry", "checking", "verifying", "device_receipt", false},
		{"dns_retry", "still_degraded", "responded_without_verification", "device_report", true},
		{"dns_retry", "recovered", "verified", "device_report", true},
		{"ios_inventory", "acknowledged", "responded_without_verification", "os_acknowledgement", true},
		{"ios_status", "not_now", "waiting_for_device", "device_receipt", false},
		{"ios_profile_repair", "acknowledged", "verifying", "os_acknowledgement", false},
	} {
		t.Run(tt.kind+"/"+tt.source, func(t *testing.T) {
			got := projectDeviceOperation(operationSource{deviceOperation: deviceOperation{Kind: tt.kind}, SourceStatus: tt.source, Current: true}, now)
			require.Equal(t, tt.state, got.State)
			require.Equal(t, tt.evidence, got.Evidence)
			require.Equal(t, tt.terminal, got.Terminal)
		})
	}
	t.Run("full inventory requires a committed receipt", func(t *testing.T) {
		source := operationSource{deviceOperation: deviceOperation{Kind: "ios_inventory", Snapshot: &operationSnapshot{Revision: "inv_fixture", CapturedAt: now}}, SourceStatus: "acknowledged", Current: true}
		require.Equal(t, "verified", projectDeviceOperation(source, now).State)
		source.Current = false
		require.Equal(t, "superseded", projectDeviceOperation(source, now).State)
	})
	t.Run("profile acknowledgement needs current observed evidence", func(t *testing.T) {
		source := operationSource{deviceOperation: deviceOperation{Kind: "ios_profile_repair"}, SourceStatus: "acknowledged", Current: true, ProfileCurrent: true}
		require.Equal(t, "observed_profile", projectDeviceOperation(source, now).Evidence)
	})
}
func TestDeviceOperationSecureLockDoesNotExpire(t *testing.T) {
	now := time.Now()
	past := now.Add(-24 * time.Hour)
	revision := int64(4)
	source := operationSource{deviceOperation: deviceOperation{Kind: "lock", DesiredRevision: &revision, ExpiresAt: &past}, Current: true, Platform: "android", CurrentRevision: 4, DesiredLocked: true}
	result := projectDeviceOperation(source, now)
	require.Nil(t, result.ExpiresAt)
	require.False(t, result.Terminal)
	source.AppliedRevision = 4
	source.AppliedActive = true
	result = projectDeviceOperation(source, now)
	require.Equal(t, "responded_without_verification", result.State)
	source.CurrentRevision = 5
	require.Equal(t, "superseded", projectDeviceOperation(source, now).State)
	source.CurrentRevision = 4
	source.Removed = true
	require.Equal(t, "authoritative_unenrollment", projectDeviceOperation(source, now).ResultCode)
	source.Removed = false
	source.Platform = "ios"
	require.Equal(t, "expired", projectDeviceOperation(source, now).State)
	source.DesiredLocked = false
	require.Equal(t, "desired_state_cleared", projectDeviceOperation(source, now).ResultCode)
}
