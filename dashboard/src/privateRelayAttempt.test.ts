import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {
  PRIVATE_RELAY_RECENT_WINDOW_MS,
  privateRelayAttemptStateFor,
} from './privateRelayAttempt'

const deviceSource = readFileSync(new URL('./views/InternalDeviceDetailView.vue', import.meta.url), 'utf8')

describe('iCloud Private Relay attempt presentation', () => {
  it('classifies no detection, a recent attempt, and an older attempt factually', () => {
    const now = Date.parse('2026-08-13T12:00:00Z')

    expect(privateRelayAttemptStateFor(null, now)).toBe('none')
    expect(privateRelayAttemptStateFor(new Date(now - PRIVATE_RELAY_RECENT_WINDOW_MS + 1).toISOString(), now)).toBe('recent')
    expect(privateRelayAttemptStateFor(new Date(now - PRIVATE_RELAY_RECENT_WINDOW_MS - 1).toISOString(), now)).toBe('previous')
  })

  it('shows the factual attempt state and timestamp only in the iOS section', () => {
    expect(deviceSource).toContain("device.platform === 'ios'")
    expect(deviceSource).toContain('last_private_relay_attempt_at: string | null')
    expect(deviceSource).toContain('privateRelayAttemptIsRecent')
    expect(deviceSource).toContain('device_detail.ios.private_relay_recent_attempt_detected')
    expect(deviceSource).toContain('device_detail.ios.private_relay_attempt_detected_previously')
    expect(deviceSource).toContain('device_detail.ios.private_relay_no_attempt_detected')
    expect(deviceSource).toContain('device_detail.ios.private_relay_last_detected')
    expect(deviceSource).not.toContain('private_relay_enabled')
  })
})
