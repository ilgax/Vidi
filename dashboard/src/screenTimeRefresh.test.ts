import {describe, expect, it} from 'vitest'
import {
  SCREEN_TIME_FRESHNESS_MS,
  isScreenTimeSnapshotFresh,
  shouldAutoRequestScreenTime,
} from './screenTimeRefresh'

describe('screen-time refresh policy', () => {
  const now = Date.parse('2026-08-22T15:31:00Z')

  it('does not request a recent snapshot', () => {
    const serverObservedAt = new Date(now - SCREEN_TIME_FRESHNESS_MS + 1).toISOString()

    expect(isScreenTimeSnapshotFresh(serverObservedAt, now)).toBe(true)
    expect(shouldAutoRequestScreenTime(serverObservedAt, false, false, now)).toBe(false)
  })

  it('renders stale data as refreshable and requests once in the background', () => {
    const serverObservedAt = new Date(now - SCREEN_TIME_FRESHNESS_MS - 1).toISOString()

    expect(isScreenTimeSnapshotFresh(serverObservedAt, now)).toBe(false)
    expect(shouldAutoRequestScreenTime(serverObservedAt, false, false, now)).toBe(true)
    expect(shouldAutoRequestScreenTime(serverObservedAt, false, true, now)).toBe(false)
  })

  it('requests when there is no snapshot, but never duplicates a pending request', () => {
    expect(shouldAutoRequestScreenTime(null, false, false, now)).toBe(true)
    expect(shouldAutoRequestScreenTime(undefined, true, false, now)).toBe(false)
  })

  it('uses the server-observed completion time instead of device capture time', () => {
    const serverObservedAt = new Date(now - 2 * 60_000).toISOString()
    const deviceCapturedAt = new Date(now - 2 * 24 * 60 * 60_000).toISOString()

    expect(isScreenTimeSnapshotFresh(serverObservedAt, now)).toBe(true)
    expect(isScreenTimeSnapshotFresh(deviceCapturedAt, now)).toBe(false)
    expect(shouldAutoRequestScreenTime(serverObservedAt, false, false, now)).toBe(false)
  })

  it('treats a response without an authoritative server timestamp as stale', () => {
    expect(isScreenTimeSnapshotFresh(null, now)).toBe(false)
    expect(shouldAutoRequestScreenTime(null, false, false, now)).toBe(true)
  })
})
