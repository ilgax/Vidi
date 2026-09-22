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
      protocol_version: 2,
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

it('reconnects on same-token teacher switches and fences every old callback', () => {
  vi.useFakeTimers()
  const store = useWsStore()
  store.connect('jwt-token')
  const old = FakeWebSocket.instances[0]!
  old.readyState = 1
  const close = old.onclose, message = old.onmessage, open = old.onopen
  storage.set('impersonate_id', 'teacher-2')
  storage.set('impersonate_user', JSON.stringify({id: 'teacher-2', role: 'teacher'}))
  store.connect('jwt-token')
  const next = FakeWebSocket.instances[1]!
  open?.(); close?.(); message?.({data: JSON.stringify({type: 'auth_ok'})})
  expect(store.status).toBe('connecting')
  next.onopen?.()
  expect(JSON.parse(next.sent[0]!)).toMatchObject({impersonate_id: 'teacher-2', protocol_version: 2})
  vi.advanceTimersByTime(60000)
  expect(FakeWebSocket.instances).toHaveLength(2)
  store.disconnect(); vi.useRealTimers()
})
it('reference counts scopes and enables only the latest acknowledged generation', () => {
  vi.useFakeTimers()
  const store = useWsStore(), handler = vi.fn()
  const a = store.subscribe({topic: 'dns_log', scope: {device: 'dvc_fixture'}})
  const b = store.subscribe({topic: 'dns_log', scope: {device: 'dvc_fixture'}})
  store.on('reconcile', handler)
  store.connect('jwt-token')
  const socket = FakeWebSocket.instances[0]!
  socket.onmessage?.({data: JSON.stringify({type: 'auth_ok', protocol_version: 2})})
  expect(JSON.parse(socket.sent.at(-1)!)).toMatchObject({generation: 1, subscriptions: [{topic: 'dns_log', scope: {device: 'dvc_fixture'}}]})
  a(); vi.advanceTimersByTime(250)
  expect(JSON.parse(socket.sent.at(-1)!)).toMatchObject({generation: 1})
  b(); vi.advanceTimersByTime(250)
  expect(JSON.parse(socket.sent.at(-1)!)).toMatchObject({generation: 2, subscriptions: []})
  socket.onmessage?.({data: JSON.stringify({type: 'subscriptions_ack', data: {generation: 1, accepted: true}})})
  expect(handler).not.toHaveBeenCalled()
  socket.onmessage?.({data: JSON.stringify({type: 'subscriptions_ack', data: {generation: 2, accepted: true}})})
  expect(handler).toHaveBeenCalledTimes(1)
  store.disconnect(); vi.useRealTimers()
})
it('reconciles immediately against legacy auth_ok without waiting for an ack', () => {
  const store = useWsStore(), handler = vi.fn()
  store.on('reconcile', handler); store.connect('jwt-token')
  const socket = FakeWebSocket.instances[0]!
  socket.onmessage?.({data: JSON.stringify({type: 'auth_ok'})})
  expect(store.protocolVersion).toBe(1); expect(handler).toHaveBeenCalledTimes(1)
  expect(socket.sent).toHaveLength(0)
  store.disconnect()
})

function receive(socket: FakeWebSocket, message: unknown) { socket.onmessage?.({data: JSON.stringify(message)}) }
it('retains a still-desired accepted stream after rejection and retries without reviving removals', () => {
  vi.useFakeTimers()
  const store = useWsStore(), handler = vi.fn()
  store.on('dns_log', handler, {device: 'dvc_a'})
  store.connect('jwt-token')
  const socket = FakeWebSocket.instances[0]!
  receive(socket, {type: 'auth_ok', protocol_version: 2})
  receive(socket, {type: 'subscriptions_ack', data: {generation: 1, accepted: true}})
  const release = store.subscribe({topic: 'device_health', scope: {device: 'dvc_b'}})
  vi.advanceTimersByTime(250)
  receive(socket, {type: 'subscriptions_ack', data: {generation: 2, accepted: false}})
  expect(store.subscriptionState).toBe('degraded')
  const row = {id: 1, device_id: 'dvc_a', domain: 'example.test', queried_at: '2026-09-22T12:00:00Z', blocked: false}
  receive(socket, {type: 'dns_logs_batch', generation: 1, data: [row]})
  expect(handler).toHaveBeenCalledTimes(1)
  vi.advanceTimersByTime(1000)
  expect(JSON.parse(socket.sent.at(-1)!)).toMatchObject({generation: 3})
  receive(socket, {type: 'subscriptions_ack', data: {generation: 2, accepted: false}})
  expect(store.subscriptionState).toBe('pending')
  store.off('dns_log', handler)
  const replacement = vi.fn()
  store.on('dns_log', replacement, {device: 'dvc_c'})
  receive(socket, {type: 'dns_logs_batch', generation: 1, data: [row]})
  expect(replacement).not.toHaveBeenCalled()
  release(); store.disconnect(); expect(vi.getTimerCount()).toBe(0); vi.useRealTimers()
})
it.each(['missing', 'rate-limited'])('bounds recovery from a %s acknowledgement', reason => {
  vi.useFakeTimers()
  const store = useWsStore(), reconcile = vi.fn()
  store.on('resync_required', reconcile)
  store.connect('jwt-token')
  const socket = FakeWebSocket.instances[0]!
  receive(socket, {type: 'auth_ok', protocol_version: 2})
  if (reason === 'rate-limited') receive(socket, {type: 'subscriptions_ack', data: {generation: 0, accepted: false}})
  vi.advanceTimersByTime(40000)
  expect(socket.readyState).toBe(3)
  expect(store.subscriptionState).toBe('degraded')
  expect(socket.sent).toHaveLength(4)
  expect(reconcile).toHaveBeenCalled()
  store.disconnect(); expect(vi.getTimerCount()).toBe(0); vi.useRealTimers()
})
