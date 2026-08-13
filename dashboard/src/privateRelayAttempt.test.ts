import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'

const deviceSource = readFileSync(new URL('./views/DeviceDetailView.vue', import.meta.url), 'utf8')

describe('iCloud Private Relay attempt presentation', () => {
  it('shows the factual attempt state and timestamp only in the iOS section', () => {
    expect(deviceSource).toContain("device.platform === 'ios'")
    expect(deviceSource).toContain('last_private_relay_attempt_at: string | null')
    expect(deviceSource).toContain('device.last_private_relay_attempt_at ?')
    expect(deviceSource).toContain('device_detail.ios.private_relay_attempt_detected')
    expect(deviceSource).toContain('device_detail.ios.private_relay_no_attempt_detected')
    expect(deviceSource).toContain('device_detail.ios.private_relay_last_detected')
    expect(deviceSource).not.toContain('private_relay_enabled')
  })
})
