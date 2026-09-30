package api

import (
	"fmt"
	"time"
)

// Authenticated Android enforcement evidence, independent of FCM delivery.
// Desired revision is the existing device.lock_revision; applied is device-local.
type SecureLockHealth struct {
	LocalOverrideRevision       *int64 `json:"local_override_revision,omitempty"`
	AppliedRevision             int64  `json:"applied_revision"`
	Active                      bool   `json:"active"`
	DeviceAdminActive           bool   `json:"device_admin_active"`
	SecureCredential            bool   `json:"secure_credential"`
	AccessibilityEnabled        bool   `json:"accessibility_enabled"`
	AccessibilityConnected      bool   `json:"accessibility_connected"`
	AccessibilityOverlayActive  bool   `json:"accessibility_overlay_active"`
	ApplicationOverlayAvailable bool   `json:"application_overlay_available"`
	ApplicationOverlayActive    bool   `json:"application_overlay_active"`
	KeyguardLocked              bool   `json:"keyguard_locked"`
	SystemLockSucceeded         bool   `json:"system_lock_succeeded"`
}

func (h *SecureLockHealth) normalize() error {
	if h == nil {
		return nil
	}
	if h.LocalOverrideRevision != nil && (*h.LocalOverrideRevision < 0 || *h.LocalOverrideRevision > h.AppliedRevision) {
		return fmt.Errorf("invalid local override revision")
	}
	if h.AppliedRevision < 0 || (h.AccessibilityOverlayActive && h.ApplicationOverlayActive) {
		return fmt.Errorf("invalid Secure Lock enforcement health")
	}
	return nil
}

func deviceLockUntil(platform string, duration *int, now time.Time) time.Time {
	if platform != "android" && duration != nil && *duration > 0 {
		return now.UTC().Add(time.Duration(*duration) * time.Minute)
	}
	// Preserve the existing wire/database shape; Android never interprets this as an expiry.
	return time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
}
