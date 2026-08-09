import { describe, expect, it } from 'vitest'
import { iosBatteryPercentage } from './iosFormatting'

describe('iosBatteryPercentage', () => {
  it.each([
    [0, 0],
    [1, 100],
    [0.84, 84],
  ])('formats Apple BatteryLevel %s as %s percent', (level, expected) => {
    expect(iosBatteryPercentage(level)).toBe(expected)
  })

  it.each([-1, 84, null, undefined, Number.NaN, Number.POSITIVE_INFINITY])(
    'returns null for unknown or invalid BatteryLevel %s',
    (level) => {
      expect(iosBatteryPercentage(level)).toBeNull()
    },
  )
})
