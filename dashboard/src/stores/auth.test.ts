import {beforeEach, describe, expect, it, vi} from 'vitest'
import {createPinia, setActivePinia} from 'pinia'

const harness = vi.hoisted(() => {
  const values = new Map<string, string>()
  const storage = {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
    removeItem: (key: string) => values.delete(key),
    clear: () => values.clear(),
  }
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: storage,
  })
  return {
    api: {
      delete: vi.fn(),
      get: vi.fn(),
      post: vi.fn(),
      put: vi.fn(),
    },
    requestFcmToken: vi.fn(),
    revokeFcmToken: vi.fn(),
    ws: {connect: vi.fn(), disconnect: vi.fn()},
    storage,
  }
})

vi.mock('../api', () => ({default: harness.api}))
vi.mock('../firebase', () => ({
  requestFcmToken: harness.requestFcmToken,
  revokeFcmToken: harness.revokeFcmToken,
}))
vi.mock('./ws', () => ({useWsStore: () => harness.ws}))
vi.mock('@simplewebauthn/browser', () => ({
  startAuthentication: vi.fn(),
  startRegistration: vi.fn(),
}))

import {useAuthStore} from './auth'

function user(id: string) {
  return {id, name: id, surname: null, role: 'teacher', is_active: true}
}

describe('browser FCM session ownership', () => {
  let currentUser = user('teacher-a')

  beforeEach(() => {
    setActivePinia(createPinia())
    harness.storage.clear()
    harness.api.delete.mockReset().mockResolvedValue({})
    harness.api.put.mockReset().mockResolvedValue({})
    harness.api.get.mockReset().mockImplementation(async (path: string) => {
      if (path === '/auth/me') return {data: {data: currentUser}}
      return {data: {data: []}}
    })
    harness.api.post.mockReset().mockImplementation(async (_path: string, body: URLSearchParams) => ({
      data: {access_token: body.get('username') === 'teacher-b' ? 'token-b' : 'token-a'},
    }))
    harness.requestFcmToken.mockReset().mockResolvedValue('browser-token')
    harness.revokeFcmToken.mockReset().mockResolvedValue(undefined)
    harness.ws.connect.mockReset()
    harness.ws.disconnect.mockReset()
  })

  it('registers the current browser token, unregisters it on logout, and switches accounts cleanly', async () => {
    const auth = useAuthStore()
    await auth.login('teacher-a', 'password')

    expect(harness.api.put).toHaveBeenCalledWith('/auth/fcm-token', {token: 'browser-token'})
    expect(harness.storage.getItem('fcm_token')).toBe('browser-token')

    await auth.logout()
    expect(harness.api.delete).toHaveBeenCalledWith('/auth/fcm-token', {
      data: {token: 'browser-token'},
    })
    expect(harness.revokeFcmToken).toHaveBeenCalled()
    expect(harness.storage.getItem('fcm_token')).toBeNull()
    expect(auth.user).toBeNull()
    expect(auth.token).toBeNull()

    currentUser = user('teacher-b')
    await auth.login('teacher-b', 'password')
    expect(auth.user?.id).toBe('teacher-b')
    expect(harness.api.put).toHaveBeenLastCalledWith('/auth/fcm-token', {token: 'browser-token'})
  })

  it('revokes the local Firebase registration even when backend unregistration fails', async () => {
    const auth = useAuthStore()
    await auth.login('teacher-a', 'password')
    harness.api.delete.mockRejectedValueOnce(new Error('backend unavailable'))

    await auth.logout()

    expect(harness.revokeFcmToken).toHaveBeenCalled()
    expect(auth.user).toBeNull()
    expect(auth.token).toBeNull()
    expect(harness.storage.getItem('fcm_token')).toBeNull()
    expect(harness.ws.disconnect).toHaveBeenCalled()
  })
})
