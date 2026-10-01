import {describe, expect, it} from 'vitest'
import {
  formatDeviceDate,
  formatDeviceDateTime,
  formatDeviceLogTime,
  formatDeviceShortDate,
  formatDeviceTime,
  formatRelativeTime,
} from './deviceDetailFormatting'

describe('device detail timestamp formatting', () => {
  const timestamp = '2026-08-13T15:31:42Z'

  it('formats enrollment as a date only', () => {
    const formatted = formatDeviceDate(timestamp)

    expect(formatted).not.toContain(':')
    expect(formatted).not.toContain('42')
  })

  it('spells out the month in long-form dates', () => {
    expect(formatDeviceDate('2026-09-14T12:00:00Z')).toBe('14 September 2026')
    expect(formatDeviceDate('2026-09-14T12:00:00Z', 'en')).toBe('14 September 2026')
    expect(formatDeviceDate('2026-09-14T12:00:00Z', 'tr')).toBe('14 Eylül 2026')
  })

  it('formats compact dates as dd/mm/yyyy', () => {
    expect(formatDeviceShortDate('2026-09-04T12:00:00Z')).toBe('04/09/2026')
    expect(formatDeviceDateTime('2026-09-04T12:00:00Z')).toMatch(/^04\/09\/2026 \d{2}:\d{2}$/)
  })

  it('formats device times without seconds', () => {
    const formatted = formatDeviceTime(timestamp)

    expect(formatted).toMatch(/^\d{1,2}:\d{2}$/)
    expect(formatted).not.toContain('42')
  })

  it('formats log times with seconds', () => {
    expect(formatDeviceLogTime(timestamp)).toMatch(/^\d{1,2}:\d{2}:\d{2}$/)
  })

  it('formats operational freshness relative to the shared reference time', () => {
    const now = Date.parse('2026-08-22T15:31:00Z')
    const labels = {
      justNow: 'Just now',
      minutesAgo: (minutes: number) => `${minutes} min ago`,
      hoursAgo: (hours: number) => `${hours}h ago`,
      daysAgo: (days: number) => `${days}d ago`,
      unavailable: 'None',
    }

    expect(formatRelativeTime(new Date(now - 30_000).toISOString(), now, labels)).toBe('Just now')
    expect(formatRelativeTime(new Date(now - 3 * 60_000).toISOString(), now, labels)).toBe('3 min ago')
    expect(formatRelativeTime(new Date(now - 2 * 60 * 60_000).toISOString(), now, labels)).toBe('2h ago')
    expect(formatRelativeTime(new Date(now - 2 * 24 * 60 * 60_000).toISOString(), now, labels)).toBe('2d ago')
    expect(formatRelativeTime(null, now, labels)).toBe('None')
  })

  it('keeps exact local date-time formatting available for timestamp titles', () => {
    expect(formatDeviceDateTime(timestamp)).toContain('2026')
  })
})
