import { describe, it, expect } from 'vitest'
import { deviceLockRequest, secureLockStatus, type SecureLockHealth } from './secureLock'

const now = Date.parse('2026-09-18T12:00:00Z')
const report = new Date(now).toISOString()
const healthy: SecureLockHealth = {
  applied_revision: 51, active: true, device_admin_active: true, secure_credential: true,
  accessibility_enabled: true, accessibility_connected: true, accessibility_overlay_active: true,
  application_overlay_available: true, application_overlay_active: false, keyguard_locked: true,
  system_lock_succeeded: true,
}

describe('Android Secure Lock', () => {
  it('omits Android duration while preserving iOS duration and presentation', () => {
    expect(deviceLockRequest('android', 15, 'Focus', 'image')).toEqual({message: 'Focus', image_url: 'image'})
    expect(deviceLockRequest('ios', 15, 'Focus', 'image')).toEqual({duration_mins: 15, message: 'Focus', image_url: 'image'})
  })
  it('does not confuse command delivery with applied revision', () => {
    expect(secureLockStatus(true, 52, healthy, report, now)).toBe('pending')
    expect(secureLockStatus(true, 51, undefined, report, now)).toBe('pending')
    expect(secureLockStatus(true, 51, healthy, report, now)).toBe('securely_locked')
  })
  it('reports fallback and missing security capabilities as degraded', () => {
    for (const key of ['device_admin_active', 'secure_credential', 'accessibility_enabled', 'accessibility_connected', 'system_lock_succeeded']) {
      expect(secureLockStatus(true, 51, {...healthy, [key]: false}, report, now)).toBe('degraded')
    }
    expect(secureLockStatus(true, 51, {...healthy, accessibility_overlay_active: false, application_overlay_active: true}, report, now)).toBe('degraded')
  })
  it('requires current evidence of an attached blocker', () => {
    expect(secureLockStatus(true, 51, {...healthy, accessibility_overlay_active: false}, report, now)).toBe('degraded')
    expect(secureLockStatus(true, 51, {...healthy, accessibility_overlay_active: false, keyguard_locked: false}, report, now)).toBe('enforcement_lost')
    expect(secureLockStatus(true, 51, healthy, report, now + 300_000)).toBe('enforcement_lost')
  })
  it('recognizes Accessibility containment after Android PIN dismissal', () => {
    expect(secureLockStatus(true, 51, {...healthy, keyguard_locked: false}, report, now)).toBe('securely_locked')
  })
  it('reports a fresh current local override while newer teacher locks remain pending', () => {
    const overridden = {...healthy, active: false, accessibility_overlay_active: false, local_override_revision: 51}
    expect(secureLockStatus(true, 51, overridden, report, now)).toBe('locally_overridden')
    expect(secureLockStatus(true, 52, overridden, report, now)).toBe('pending')
    expect(secureLockStatus(true, 51, overridden, report, now + 300_000)).toBe('enforcement_lost')
  })
  it('keeps offline unlock pending until the device applies the newer revision', () => {
    expect(secureLockStatus(false, 52, healthy, report, now)).toBe('pending')
    expect(secureLockStatus(false, 52, {...healthy, applied_revision: 52, active: false, accessibility_overlay_active: false}, report, now)).toBe('unlocked')
    expect(secureLockStatus(false, 52, {...healthy, applied_revision: 52, active: false}, report, now)).toBe('pending')
    expect(secureLockStatus(false, 52, {...healthy, applied_revision: 52, active: false, accessibility_overlay_active: false}, report, now + 300_000)).toBe('unlocked')
  })
})
