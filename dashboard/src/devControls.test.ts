// @vitest-environment jsdom
import {describe, expect, it, vi, beforeEach} from 'vitest'
import {devElevation, devStateStatus, type DevState} from './devControls'
import api from './api'
import {startAuthentication} from '@simplewebauthn/browser'
vi.mock('./api', () => ({default: {post: vi.fn()}}))
vi.mock('@simplewebauthn/browser', () => ({startAuthentication: vi.fn()}))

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
describe('scoped developer elevation', () => {
  beforeEach(() => { vi.clearAllMocks(); localStorage.setItem('token', 'login-a') })
  it('reuses elevation briefly, but never across logins or unmount', async () => {
    vi.mocked(startAuthentication).mockResolvedValue({} as any)
    vi.mocked(api.post).mockImplementation(async (url) => ({data: {data: url.endsWith('begin') ? {options: {}, session_key: 'challenge'} : {elevation: 'opaque', expires_at: new Date(Date.now() + 300000).toISOString()}}}) as any)
    const elevation = devElevation()
    expect(await elevation.get()).toBe('opaque')
    expect(await elevation.get()).toBe('opaque')
    expect(startAuthentication).toHaveBeenCalledTimes(1)
    localStorage.setItem('token', 'login-b'); await elevation.get()
    expect(startAuthentication).toHaveBeenCalledTimes(2)
    elevation.clear(); await elevation.get()
    expect(startAuthentication).toHaveBeenCalledTimes(3)
  })
  it('cancels an in-flight ceremony when controls close', async () => {
    let resolve!: (value: any) => void
    vi.mocked(startAuthentication).mockImplementation(() => new Promise(done => { resolve = done }))
    vi.mocked(api.post).mockResolvedValue({data: {data: {options: {}, session_key: 'challenge'}}})
    const elevation = devElevation()
    const attempt = elevation.get()
    await Promise.resolve()
    elevation.clear()
    resolve({})
    await expect(attempt).rejects.toThrow('cancelled')
    expect(api.post).toHaveBeenCalledTimes(1)
  })
})
