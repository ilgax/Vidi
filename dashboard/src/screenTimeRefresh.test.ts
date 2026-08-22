import {describe, expect, it} from 'vitest'
import {
  SCREEN_TIME_FRESHNESS_MS,
  isScreenTimeSnapshotFresh,
  shouldAutoRequestScreenTime,
} from './screenTimeRefresh'

describe('screen-time refresh policy', () => {
  const now = Date.parse('2026-08-22T15:31:00Z')

  it('does not request a recent snapshot', () => {
    const capturedAt = new Date(now - SCREEN_TIME_FRESHNESS_MS + 1).toISOString()

    expect(isScreenTimeSnapshotFresh(capturedAt, now)).toBe(true)
    expect(shouldAutoRequestScreenTime(capturedAt, false, false, now)).toBe(false)
  })

  it('renders stale data as refreshable and requests once in the background', () => {
    const capturedAt = new Date(now - SCREEN_TIME_FRESHNESS_MS - 1).toISOString()

    expect(isScreenTimeSnapshotFresh(capturedAt, now)).toBe(false)
    expect(shouldAutoRequestScreenTime(capturedAt, false, false, now)).toBe(true)
    expect(shouldAutoRequestScreenTime(capturedAt, false, true, now)).toBe(false)
  })

  it('requests when there is no snapshot, but never duplicates a pending request', () => {
    expect(shouldAutoRequestScreenTime(null, false, false, now)).toBe(true)
    expect(shouldAutoRequestScreenTime(undefined, true, false, now)).toBe(false)
  })
})
