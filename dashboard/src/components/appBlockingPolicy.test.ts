import { describe, expect, it } from 'vitest'
import { filterAppBlockingCatalog, hasAppBlockingRule, isAppBlockingRuleSupported, isValidAppBlockingDuration, isValidAppBlockingIdentifier, isValidAppBlockingTime, parseAppBlockingDays, resolveAppBlockingScope, supportedAppBlockingRuleTypes } from './appBlockingPolicy'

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

  it('keeps iOS policies to ManagedSettings Phase 1 rule types', () => {
    expect(supportedAppBlockingRuleTypes('ios')).toEqual(['always_block', 'temporary_block'])
    expect(isAppBlockingRuleSupported('ios', 'daily_allowance')).toBe(false)
    expect(isAppBlockingRuleSupported('android', 'daily_allowance')).toBe(true)
  })

  it('validates iOS bundle identifiers separately from Android packages', () => {
    expect(isValidAppBlockingIdentifier('ios', 'com.example.ios-app')).toBe(true)
    expect(isValidAppBlockingIdentifier('ios', 'com.vendor.3dapp')).toBe(true)
    expect(isValidAppBlockingIdentifier('ios', 'com.example.no-dot')).toBe(true)
    expect(isValidAppBlockingIdentifier('ios', 'no-dot')).toBe(false)
    expect(isValidAppBlockingIdentifier('ios', 'com..example.app')).toBe(false)
    expect(isValidAppBlockingIdentifier('ios', 'com.example app')).toBe(false)
    expect(isValidAppBlockingIdentifier('ios', 'com.example/app')).toBe(false)
    expect(isValidAppBlockingIdentifier('ios', 'com.example.ap_p')).toBe(false)
    expect(isValidAppBlockingIdentifier('android', 'com.example.android_app')).toBe(true)
  })

  it('keeps iOS MDM inventory entries actionable before a policy exists', () => {
    const apps = [{ package_name: 'com.example.inventory', app_label: 'Inventory app', rules: {} }]
    expect(filterAppBlockingCatalog('ios', apps, '')).toEqual(apps)
    expect(filterAppBlockingCatalog('android', apps, '')).toEqual([])
  })
})
