import { readFileSync } from 'node:fs'
import { describe, expect, it, vi } from 'vitest'
import {
  requestIOSInstalledAppsOnOpen,
  type DeviceDetailRefreshClient,
} from './deviceDetailAutoRefresh'

const routerSource = readFileSync(new URL('./router.ts', import.meta.url), 'utf8')

describe('iOS device detail app inventory refresh', () => {
  it('queues a fresh InstalledApplicationList when an iOS device is opened', async () => {
    const get = vi.fn().mockResolvedValue({ data: { data: { platform: 'ios' } } })
    const post = vi.fn().mockResolvedValue({ data: { data: { command_delivery: 'pending_reconciliation' } } })
    const client = { get, post } as DeviceDetailRefreshClient

    await expect(requestIOSInstalledAppsOnOpen('device/id', client)).resolves.toBe(true)
    expect(get).toHaveBeenCalledWith('/teacher/devices/device%2Fid')
    expect(post).toHaveBeenCalledWith('/teacher/devices/device%2Fid/ios/apps/refresh')
  })

  it('does not request an installed-app inventory for Android devices', async () => {
    const get = vi.fn().mockResolvedValue({ data: { data: { platform: 'android' } } })
    const post = vi.fn()
    const client = { get, post } as DeviceDetailRefreshClient

    await expect(requestIOSInstalledAppsOnOpen('android-device', client)).resolves.toBe(false)
    expect(post).not.toHaveBeenCalled()
  })

  it('keeps navigation resilient when the background refresh is unavailable', async () => {
    const get = vi.fn().mockRejectedValue(new Error('offline'))
    const post = vi.fn()
    const client = { get, post } as DeviceDetailRefreshClient

    await expect(requestIOSInstalledAppsOnOpen('ios-device', client)).resolves.toBe(false)
    expect(post).not.toHaveBeenCalled()
  })

  it('hooks the refresh to device-detail navigation', () => {
    expect(routerSource).toContain("import { queueIOSInstalledAppsRefresh } from './deviceDetailAutoRefresh'")
    expect(routerSource).toContain('router.afterEach((to, from) =>')
    expect(routerSource).toContain("route.path === '/devices/:id'")
    expect(routerSource).toContain('queueIOSInstalledAppsRefresh(deviceId)')
  })
})
