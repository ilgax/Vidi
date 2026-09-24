import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {
  IOS_APPS_POLL_INTERVAL_MS,
  IOS_APPS_POLL_TIMEOUT_MS,
  isNewerInstalledAppsTimestamp,
  iosAppsPollTimedOut,
} from './iosAppsRefresh'

const routerSource = readFileSync(new URL('./router.ts', import.meta.url), 'utf8')
const deviceSource = readFileSync(new URL('./views/DeviceDetailView.vue', import.meta.url), 'utf8')

describe('iOS installed-app freshness helpers', () => {
  it('only completes when the persisted inventory timestamp moves forward', () => {
    expect(isNewerInstalledAppsTimestamp('2026-09-19T12:00:00Z', '2026-09-19T12:00:00Z')).toBe(false)
    expect(isNewerInstalledAppsTimestamp('2026-09-19T12:00:00Z', '2026-09-19T19:30:15Z')).toBe(true)
    expect(isNewerInstalledAppsTimestamp('2026-09-19T12:00:00Z', '2026-09-19T11:59:59Z')).toBe(false)
  })

  it('accepts the first non-null snapshot when no baseline exists and ignores nulls', () => {
    expect(isNewerInstalledAppsTimestamp(null, null)).toBe(false)
    expect(isNewerInstalledAppsTimestamp(undefined, null)).toBe(false)
    expect(isNewerInstalledAppsTimestamp(null, '2026-09-19T19:30:15Z')).toBe(true)
    expect(isNewerInstalledAppsTimestamp('2026-09-19T12:00:00Z', null)).toBe(false)
    expect(isNewerInstalledAppsTimestamp('2026-09-19T12:00:00Z', '')).toBe(false)
  })

  it('compares parsed instants instead of raw strings', () => {
    expect(isNewerInstalledAppsTimestamp('2026-09-19T12:00:00+00:00', '2026-09-19T12:00:01Z')).toBe(true)
    expect(isNewerInstalledAppsTimestamp('2026-09-19T12:00:01Z', '2026-09-19T12:00:00+00:00')).toBe(false)
  })

  it('keeps the 3 second interval and 60 second browser timeout', () => {
    expect(IOS_APPS_POLL_INTERVAL_MS).toBe(3000)
    expect(IOS_APPS_POLL_TIMEOUT_MS).toBe(60000)
    expect(iosAppsPollTimedOut(0, IOS_APPS_POLL_TIMEOUT_MS - 1)).toBe(false)
    expect(iosAppsPollTimedOut(0, IOS_APPS_POLL_TIMEOUT_MS)).toBe(true)
  })

  it('moves open-refresh ownership out of the router', () => {
    expect(routerSource).not.toContain('queueIOSInstalledAppsRefresh')
    expect(routerSource).not.toContain('deviceDetailAutoRefresh')
    expect(routerSource).not.toContain('afterEach')
    expect(routerSource).not.toContain('/ios/apps')
    expect(deviceSource).toContain('startIOSAppsRefresh')
    expect(readFileSync(new URL('./composables/useIOSDeviceApps.ts', import.meta.url), 'utf8')).toContain('installed_apps_timestamp')
  })
})