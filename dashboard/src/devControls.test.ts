// @vitest-environment jsdom
import {describe, expect, it} from 'vitest'
import {devStateStatus, type DevState} from './devControls'

describe('developer state receipts', () => {
  const settings = {dev_mode: false, bypass_blocking: false, stealth_mode: true, hidden_packages: ['com.example.app']}
  const state: DevState = {device_id: 'device', revision: 42, applied_revision: 41, desired: settings, actual: settings, reported_at: '2026-09-24T12:00:00Z', apply_error: '', status: 'synced'}
  it('ignores optimistic status without a matching revision and actual state', () => {
    expect(devStateStatus(state)).toBe('pending')
    expect(devStateStatus({...state, applied_revision: 42})).toBe('synced')
    expect(devStateStatus({...state, applied_revision: 42, actual: {...settings, stealth_mode: false}})).toBe('pending')
    expect(devStateStatus({...state, applied_revision: 42, reported_at: null})).toBe('pending')
    expect(devStateStatus({...state, apply_error: 'device_apply_failed'})).toBe('error')
  })
})
