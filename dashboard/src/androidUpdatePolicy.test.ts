import {describe, expect, it} from 'vitest'
import {androidPolicySummary, parseAndroidMinimum, validateAndroidMinimum} from './androidUpdatePolicy'

describe('Android update policy dashboard helpers', () => {
  it('validates a minimum against the automatic latest version', () => {
    expect(validateAndroidMinimum('1201', 1203)).toEqual({value: 1201, error: null})
    expect(validateAndroidMinimum('1300', 1203).error).toBe('above_latest')
    expect(validateAndroidMinimum('-1', 1203).error).toBe('negative')
  })

  it('allows zero without a known latest but rejects a positive minimum', () => {
    expect(validateAndroidMinimum('0', null)).toEqual({value: 0, error: null})
    expect(validateAndroidMinimum('1', null).error).toBe('latest_unavailable')
  })

  it('describes disabled, flexible, and immediate ranges', () => {
    expect(androidPolicySummary(1203, 0).key).toBe('android_updates.summary.minimum_disabled')
    expect(androidPolicySummary(1203, 1201).params).toMatchObject({latest: 1203, minimum: 1201})
    expect(androidPolicySummary(1203, 1203).key).toBe('android_updates.summary.minimum_is_latest')
    expect(androidPolicySummary(null, 0).key).toBe('android_updates.summary.no_latest')
  })

  it('parses only non-negative safe integer input', () => {
    expect(parseAndroidMinimum('001201')).toBe(1201)
    expect(parseAndroidMinimum('')).toBeNull()
    expect(parseAndroidMinimum('12.01')).toBeNull()
  })
})
