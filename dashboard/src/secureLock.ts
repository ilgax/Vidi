export interface SecureLockHealth {
  applied_revision: number
  active: boolean
  local_override_revision?: number | null
  device_admin_active: boolean
  secure_credential: boolean
  accessibility_enabled: boolean
  accessibility_connected: boolean
  accessibility_overlay_active: boolean
  application_overlay_available: boolean
  application_overlay_active: boolean
  keyguard_locked: boolean
  system_lock_succeeded: boolean
}

export type SecureLockStatus = 'securely_locked' | 'pending' | 'degraded' | 'enforcement_lost' | 'unlocked' | 'locally_overridden'

export function secureLockStatus(
  desiredActive: boolean, revision: number, health: SecureLockHealth | null | undefined,
  reportedAt: string | null, now: number,
): SecureLockStatus {
  if (!health || health.applied_revision < revision) {
    return !desiredActive && revision === 0 ? 'unlocked' : 'pending'
  }
  // Use the existing five-minute protection-evidence window. Old evidence cannot
  // establish current enforcement, and never implies Accessibility was disabled.
  const age = reportedAt ? now - Date.parse(reportedAt) : NaN
  const fresh = Number.isFinite(age) && age >= 0 && age < 5 * 60_000
  if (!desiredActive) return health.active || health.accessibility_overlay_active || health.application_overlay_active ? 'pending' : 'unlocked'
  if (fresh && !health.active && health.applied_revision === revision && health.local_override_revision === revision) return 'locally_overridden'
  if (!fresh || !health.active) {
    return 'enforcement_lost'
  }
  if (!health.accessibility_overlay_active && !health.application_overlay_active) {
    return health.device_admin_active && health.system_lock_succeeded && health.keyguard_locked
      ? 'degraded' : 'enforcement_lost'
  }
  if (!health.device_admin_active || !health.secure_credential || !health.accessibility_enabled ||
    !health.accessibility_connected || !health.accessibility_overlay_active ||
    !health.system_lock_succeeded) return 'degraded'
  return 'securely_locked'
}

// Only Android shows a lock image; the iOS MDM DeviceLock command has no image.
export function deviceLockRequest(platform: string, duration: number, message: string, imageUrl: string) {
  return platform === 'android'
    ? { message: message || null, image_url: imageUrl || null }
    : { duration_mins: duration || null, message: message || null }
}
