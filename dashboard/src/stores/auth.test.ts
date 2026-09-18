import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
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
      patch: vi.fn(),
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
import {startRegistration} from '@simplewebauthn/browser'

afterEach(() => {
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
})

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

describe('passkey management API', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    harness.storage.clear()
    vi.clearAllMocks()
    harness.api.get.mockResolvedValue({data: {data: [{id: 'key-b', name: 'Phone'}]}})
    harness.api.delete.mockResolvedValue({})
    harness.api.patch.mockResolvedValue({})
  })

  it('registers another credential with its chosen name on the real account', async () => {
    const options = {challenge: 'challenge'}
    const credential = {id: 'key-b'}
    harness.api.post.mockResolvedValueOnce({data: {data: {options, session_key: 'session'}}}).mockResolvedValueOnce({})
    vi.mocked(startRegistration).mockResolvedValueOnce(credential as any)
    const auth = useAuthStore()
    await auth.registerPasskey('Phone')
    expect(startRegistration).toHaveBeenCalledWith(options)
    expect(harness.api.post).toHaveBeenLastCalledWith('/auth/passkey/register/complete', {
      session_key: 'session', credential, name: 'Phone',
    }, {_skipImpersonate: true})
    expect(auth.hasPasskey).toBe(true)
  })

  it('renames/deletes only an explicit ID and retains status when another credential remains', async () => {
    const auth = useAuthStore()
    await auth.listPasskeys()
    await auth.renamePasskey('key-a', 'Laptop')
    expect(harness.api.patch).toHaveBeenCalledWith('/auth/passkey/credentials/key-a', {name: 'Laptop'}, {_skipImpersonate: true})
    await auth.deletePasskey('key-a', 'password')
    expect(harness.api.delete).toHaveBeenCalledWith('/auth/passkey/credentials/key-a', {
      _skipImpersonate: true, data: {current_password: 'password'},
    })
    await auth.listPasskeys()
    expect(auth.hasPasskey).toBe(true)
    harness.api.get.mockResolvedValueOnce({data: {data: []}})
    await auth.listPasskeys()
    expect(auth.hasPasskey).toBe(false)
  })

  it('refuses to start a passkey ceremony from another frontend origin', async () => {
    vi.stubEnv('VITE_PASSKEY_ORIGIN', 'https://panel.example.com')
    vi.stubGlobal('window', {location: {origin: 'https://vidi.example.com'}})
    const auth = useAuthStore()

    await expect(auth.registerPasskey('Phone')).rejects.toThrow(
      'Passkeys are bound to the configured passkey origin',
    )
    await expect(auth.loginWithPasskey()).rejects.toThrow(
      'Passkeys are bound to the configured passkey origin',
    )
    expect(startRegistration).not.toHaveBeenCalled()
    expect(harness.api.post).not.toHaveBeenCalled()
  })
})
