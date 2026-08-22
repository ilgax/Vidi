import {describe, expect, it} from 'vitest'
import {formatDeviceDate, formatDeviceTime} from './deviceDetailFormatting'

describe('device detail timestamp formatting', () => {
  const timestamp = '2026-08-13T15:31:42Z'

  it('formats enrollment as a date only', () => {
    const formatted = formatDeviceDate(timestamp)

    expect(formatted).not.toContain(':')
    expect(formatted).not.toContain('42')
  })

  it('formats device times without seconds', () => {
    const formatted = formatDeviceTime(timestamp)

    expect(formatted).toMatch(/^\d{1,2}:\d{2}$/)
    expect(formatted).not.toContain('42')
  })
})
