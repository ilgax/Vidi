import { describe, expect, it } from 'vitest'
import { hasAppBlockingRule, isValidAppBlockingDuration, isValidAppBlockingTime, parseAppBlockingDays, resolveAppBlockingScope } from './appBlockingPolicy'

describe('app-blocking targeting and draft validation', () => {
  it('maps all students, all devices, and one device to backend scopes', () => {
    expect(resolveAppBlockingScope('all_students', 'all', ['device-a'])).toBe('teacher')
    expect(resolveAppBlockingScope('student', 'all', ['device-a', 'device-b'])).toBe('student')
    expect(resolveAppBlockingScope('student', 'device-b', ['device-a', 'device-b'])).toBe('device')
  })

  it('shows only apps that have an explicit, inherited, or pending rule', () => {
    expect(hasAppBlockingRule({
      always_block: { mode: 'inherit', effective_mode: 'none' },
    })).toBe(false)
    expect(hasAppBlockingRule({
      always_block: { mode: 'configured', effective_mode: 'configured' },
    })).toBe(true)
    expect(hasAppBlockingRule({
      always_block: { mode: 'inherit', effective_mode: 'configured' },
    })).toBe(true)
    expect(hasAppBlockingRule({
      always_block: { mode: 'disabled', effective_mode: 'disabled' },
    })).toBe(true)
    expect(hasAppBlockingRule({}, true)).toBe(true)
  })

  it('rejects malformed or duplicate curfew days', () => {
    expect(parseAppBlockingDays('0,2,4')).toEqual([0, 2, 4])
    expect(parseAppBlockingDays('0,2,2')).toBeNull()
    expect(parseAppBlockingDays('0,7')).toBeNull()
  })

  it('bounds temporary durations', () => {
    expect(isValidAppBlockingDuration(1)).toBe(true)
    expect(isValidAppBlockingDuration(10080)).toBe(true)
    expect(isValidAppBlockingDuration(0)).toBe(false)
    expect(isValidAppBlockingDuration(10081)).toBe(false)
  })

  it('validates curfew clock values', () => {
    expect(isValidAppBlockingTime('20:00')).toBe(true)
    expect(isValidAppBlockingTime('24:00')).toBe(false)
    expect(isValidAppBlockingTime('07:60')).toBe(false)
  })
})
