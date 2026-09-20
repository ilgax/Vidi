// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import api, {TOKEN_REFRESHED_EVENT} from './api'

const storage = new Map<string, string>()

beforeEach(() => {
  storage.clear()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  })
})

afterEach(() => {
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function captureWith(responseHeaders: Record<string, string> = {}) {
  let captured: any
  api.defaults.adapter = async (config) => {
    captured = config
    return {
      data: {data: 'ok'},
      status: 200,
      statusText: 'OK',
      headers: responseHeaders,
      config,
    }
  }
  return () => captured
}

describe('dashboard API client', () => {
  it('keeps the bearer and teacher impersonation headers unchanged', async () => {
    storage.set('token', 'jwt-token')
    storage.set('impersonate_id', 'teacher-1')
    storage.set('impersonate_user', JSON.stringify({ id: 'teacher-1', role: 'teacher' }))
    const captured = captureWith()

    await api.get('/teacher/devices')

    const headers = captured().headers
    expect(headers.Authorization).toBe('Bearer jwt-token')
    expect(headers['X-Impersonate']).toBe('teacher-1')
  })

  it('does not attach a legacy student impersonation header', async () => {
    storage.set('token', 'jwt-token')
    storage.set('impersonate_id', 'student-1')
    storage.set('impersonate_user', JSON.stringify({ id: 'student-1', role: 'student' }))
    const captured = captureWith()

    await api.get('/teacher/devices')

    expect(captured().headers['X-Impersonate']).toBeUndefined()
  })

  it('reads a cross-origin X-New-Token refresh and replaces the stored token', async () => {
    storage.set('token', 'stale')
    captureWith({'x-new-token': 'fresh-token'})
    const listener = vi.fn()
    window.addEventListener(TOKEN_REFRESHED_EVENT, listener)

    await api.get('/auth/me')

    expect(storage.get('token')).toBe('fresh-token')
    expect(listener).toHaveBeenCalledTimes(1)
    window.removeEventListener(TOKEN_REFRESHED_EVENT, listener)
  })
})
