import {afterEach, describe, expect, it, vi} from 'vitest'
import {
  configuredPasskeyOrigin,
  isPasskeyOriginCurrent,
  passkeyHost,
  passkeyLoginUrl,
} from './passkeyOrigin'

afterEach(() => {
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
})

describe('passkey origin resolution', () => {
  it('allows same-origin ceremonies when the build variable is absent', () => {
    vi.stubEnv('VITE_PASSKEY_ORIGIN', '')
    vi.stubGlobal('window', {
      location: {origin: 'http://localhost:5173', hostname: 'localhost'},
    })

    expect(configuredPasskeyOrigin()).toBeNull()
    expect(isPasskeyOriginCurrent()).toBe(true)
    expect(passkeyLoginUrl()).toBe('')
  })

  it('treats another frontend hostname as incompatible with the configured RP', () => {
    vi.stubEnv('VITE_PASSKEY_ORIGIN', 'https://panel.example.com')
    vi.stubGlobal('window', {
      location: {origin: 'https://vidi.example.com', hostname: 'vidi.example.com'},
    })

    expect(isPasskeyOriginCurrent()).toBe(false)
    expect(passkeyHost()).toBe('panel.example.com')
    expect(passkeyLoginUrl()).toBe('https://panel.example.com/login')
  })

  it('keeps the configured RP origin usable', () => {
    vi.stubEnv('VITE_PASSKEY_ORIGIN', 'https://panel.example.com')
    vi.stubGlobal('window', {
      location: {origin: 'https://panel.example.com', hostname: 'panel.example.com'},
    })

    expect(configuredPasskeyOrigin()).toBe('https://panel.example.com')
    expect(isPasskeyOriginCurrent()).toBe(true)
  })

  it('rejects malformed configured values', () => {
    for (const value of [
      'ftp://panel.example.com',
      'https://panel.example.com?next=1',
      'https://panel.example.com/account',
      'panel.example.com',
    ]) {
      vi.stubEnv('VITE_PASSKEY_ORIGIN', value)
      expect(() => configuredPasskeyOrigin()).toThrow()
    }
  })
})