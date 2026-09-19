import {afterEach, describe, expect, it, vi} from 'vitest'
import {configuredVidiOrigin, vidiApiBaseUrl, vidiOrigin, vidiPublicUrl, vidiWsUrl} from './vidiOrigin'

afterEach(() => {
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
  vi.resetModules()
})

describe('canonical Vidi origin', () => {
  it('uses the configured HTTPS origin and strips a trailing slash', () => {
    vi.stubEnv('VITE_VIDI_ORIGIN', 'https://vidi.example.com/')

    expect(configuredVidiOrigin()).toBe('https://vidi.example.com')
    expect(vidiOrigin()).toBe('https://vidi.example.com')
  })

  it('rejects credentials, query, fragment, path, and non-HTTPS values', () => {
    for (const value of [
      'http://vidi.example.com',
      'https://user:pass@vidi.example.com',
      'https://vidi.example.com/api',
      'https://vidi.example.com?next=1',
      'https://vidi.example.com#fragment',
      'not-a-url',
    ]) {
      vi.stubEnv('VITE_VIDI_ORIGIN', value)
      expect(() => configuredVidiOrigin()).toThrow()
    }
  })

  it('keeps same-origin development behavior when the build variable is absent', () => {
    vi.stubEnv('VITE_VIDI_ORIGIN', '')
    vi.stubGlobal('window', {location: {origin: 'http://localhost:5173'}})

    expect(configuredVidiOrigin()).toBeNull()
    expect(vidiOrigin()).toBe('http://localhost:5173')
    expect(vidiApiBaseUrl()).toBe('/api')
    expect(vidiWsUrl()).toBe('ws://localhost:5173/api/ws')
  })

  it('targets canonical API, WebSocket, and public links from the panel hostname', () => {
    vi.stubEnv('VITE_VIDI_ORIGIN', 'https://vidi.example.com')
    vi.stubGlobal('window', {location: {origin: 'https://panel.example.com'}})

    expect(vidiApiBaseUrl()).toBe('https://vidi.example.com/api')
    expect(vidiWsUrl()).toBe('wss://vidi.example.com/api/ws')
    expect(vidiPublicUrl('/api/mdm/profile/token-1')).toBe(
      'https://vidi.example.com/api/mdm/profile/token-1',
    )
  })

  it('creates the dashboard HTTP client against the canonical API base', async () => {
    vi.stubEnv('VITE_VIDI_ORIGIN', 'https://vidi.example.com')
    vi.resetModules()

    const {default: api} = await import('./api')
    expect(api.defaults.baseURL).toBe('https://vidi.example.com/api')
  })

  it('keeps the relative API base for the local development proxy', async () => {
    vi.stubEnv('VITE_VIDI_ORIGIN', '')
    vi.resetModules()

    const {default: api} = await import('./api')
    expect(api.defaults.baseURL).toBe('/api')
  })
})