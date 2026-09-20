import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {createPinia, setActivePinia} from 'pinia'
import {useWsStore} from './ws'

class FakeWebSocket {
  static instances: FakeWebSocket[] = []
  static OPEN = 1
  onopen: (() => void) | null = null
  onmessage: ((event: {data: string}) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  readyState = 0
  sent: string[] = []
  url: string

  constructor(url: string) {
    this.url = url
    FakeWebSocket.instances.push(this)
  }

  send(data: string): void {
    this.sent.push(data)
  }

  close(): void {
    this.readyState = 3
  }
}

let storage: Map<string, string>

beforeEach(() => {
  setActivePinia(createPinia())
  FakeWebSocket.instances = []
  storage = new Map()
  vi.stubGlobal('WebSocket', FakeWebSocket)
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  })
  vi.stubEnv('VITE_VIDI_ORIGIN', 'https://vidi.example.com')
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
  vi.resetModules()
})

describe('dashboard WebSocket endpoint', () => {
  it('connects to the canonical Vidi endpoint from the panel hostname', () => {
    vi.stubGlobal('window', {location: {origin: 'https://panel.example.com'}})
    const store = useWsStore()

    store.connect('jwt-token')

    expect(FakeWebSocket.instances[0].url).toBe('wss://vidi.example.com/api/ws')
    expect(FakeWebSocket.instances[0].url).not.toContain('panel.example.com')
  })

  it('sends the unchanged auth frame and impersonation identity', () => {
    const store = useWsStore()
    storage.set('impersonate_id', 'teacher-1')
    storage.set('impersonate_user', JSON.stringify({ id: 'teacher-1', role: 'teacher' }))

    store.connect('jwt-token')
    FakeWebSocket.instances[0].onopen?.()

    expect(JSON.parse(FakeWebSocket.instances[0].sent[0])).toEqual({
      type: 'auth',
      token: 'jwt-token',
      impersonate_id: 'teacher-1',
    })
  })

  it('keeps same-origin behavior without the canonical build variable', () => {
    vi.stubEnv('VITE_VIDI_ORIGIN', '')
    vi.stubGlobal('window', {location: {origin: 'http://localhost:5173'}})
    const store = useWsStore()

    store.connect('jwt-token')

    expect(FakeWebSocket.instances[0].url).toBe('ws://localhost:5173/api/ws')
  })
})
