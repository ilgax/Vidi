import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref, type EffectScope } from 'vue'
import api from '../api'
import { useTokenDetail } from './useTokenDetail'
import { profileUrl, tokenStatus, validExpiration, type EnrollmentToken } from '../enrollmentToken'

vi.mock('../api', () => ({ default: { get: vi.fn() } }))
const get = vi.mocked(api.get)
let scope: EffectScope
let doc: EventTarget & { hidden: boolean }
const active: EnrollmentToken = {
  id: 'token-a', token: 'manual_code-123', student_id: 'student-a',
  expires_at: '2026-09-09T12:15:00Z', used_at: null, device_id: null,
}
const response = (token = active) => ({ data: { data: { ...token } } })
const flush = async () => { await Promise.resolve(); await nextTick() }
function start(id = ref('token-a')) {
  scope = effectScope()
  return scope.run(() => useTokenDetail(id))!
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-09-09T12:00:00Z'))
  doc = Object.assign(new EventTarget(), { hidden: false })
  vi.stubGlobal('document', doc)
  get.mockReset().mockResolvedValue(response())
})
afterEach(() => {
  scope?.stop()
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
  vi.useRealTimers()
})

describe('enrollment token detail lifecycle', () => {
  it('loads directly by id and stops polling after enrollment with a device link', async () => {
    const state = start()
    await flush()
    expect(get).toHaveBeenCalledWith('/teacher/tokens/token-a', expect.any(Object))
    expect(state.status.value).toBe('active')
    get.mockResolvedValue(response({ ...active, used_at: '2026-09-09T12:00:03Z', device_id: 'device-a' }))
    await vi.advanceTimersByTimeAsync(5000)
    expect(state.status.value).toBe('used')
    expect(state.token.value?.device_id).toBe('device-a')
    await vi.advanceTimersByTimeAsync(60000)
    expect(get).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('expires locally and makes only one final read at expiration', async () => {
    get.mockResolvedValue(response({ ...active, expires_at: '2026-09-09T12:00:02Z' }))
    const state = start()
    await flush()
    await vi.advanceTimersByTimeAsync(2000)
    expect(state.status.value).toBe('expired')
    await vi.advanceTimersByTimeAsync(60000)
    expect(get).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('does not poll a directly opened used or expired token', async () => {
    get.mockResolvedValue(response({ ...active, expires_at: '2026-09-09T11:00:00Z' }))
    const state = start()
    await flush()
    expect(state.status.value).toBe('expired')
    await vi.advanceTimersByTimeAsync(60000)
    doc.hidden = true
    doc.dispatchEvent(new Event('visibilitychange'))
    doc.hidden = false
    doc.dispatchEvent(new Event('visibilitychange'))
    await flush()
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('pauses in hidden tabs and reconciles enrollment after expiry on return', async () => {
    const state = start()
    await flush()
    doc.hidden = true
    doc.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(16 * 60000)
    expect(get).toHaveBeenCalledTimes(1)
    expect(state.status.value).toBe('expired')
    get.mockResolvedValue(response({ ...active, used_at: '2026-09-09T12:01:00Z', device_id: 'device-a' }))
    doc.hidden = false
    doc.dispatchEvent(new Event('visibilitychange'))
    await flush()
    expect(state.status.value).toBe('used')
  })

  it('bounds checks for long-lived tokens and allows explicit resume', async () => {
    get.mockResolvedValue(response({ ...active, expires_at: '2026-09-10T12:00:00Z' }))
    const state = start()
    await flush()
    await vi.advanceTimersByTimeAsync(16 * 60000)
    expect(state.paused.value).toBe(true)
    expect(get).toHaveBeenCalledTimes(181)
    await state.refresh()
    expect(state.paused.value).toBe(false)
    await vi.advanceTimersByTimeAsync(5000)
    expect(get).toHaveBeenCalledTimes(183)
  })

  it.each(['used', 'expired', 'unavailable'] as const)('reconciles once at expiry after the polling limit: %s', async (expectedStatus) => {
    const longLived = { ...active, expires_at: '2026-09-09T12:30:00Z' }
    get.mockResolvedValue(response(longLived))
    const state = start()
    await flush()
    await vi.advanceTimersByTimeAsync(15 * 60000)
    expect(state.paused.value).toBe(true)
    expect(get).toHaveBeenCalledTimes(181) // Initial read plus 180 periodic checks.
    await vi.advanceTimersByTimeAsync(5 * 60000)
    expect(get).toHaveBeenCalledTimes(181)

    if (expectedStatus === 'unavailable') get.mockRejectedValue({ response: { status: 404 } })
    else get.mockResolvedValue(response(expectedStatus === 'used'
      ? { ...longLived, used_at: '2026-09-09T12:20:00Z', device_id: 'device-a' }
      : longLived))
    await vi.advanceTimersByTimeAsync(10 * 60000)
    expect(get).toHaveBeenCalledTimes(182)
    expect(state.status.value).toBe(expectedStatus === 'unavailable' ? null : expectedStatus)
    if (expectedStatus === 'unavailable') {
      expect(state.token.value).toBeNull()
      expect(state.error.value).toBe('tokens.detail.unavailable')
    } else {
      expect(state.token.value?.device_id).toBe(expectedStatus === 'used' ? 'device-a' : null)
      expect(state.paused.value).toBe(false)
    }
    await vi.advanceTimersByTimeAsync(30 * 60000)
    expect(get).toHaveBeenCalledTimes(182)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('defers expiry reconciliation after the polling limit until the tab is visible', async () => {
    const longLived = { ...active, expires_at: '2026-09-09T12:30:00Z' }
    get.mockResolvedValue(response(longLived))
    const state = start()
    await flush()
    await vi.advanceTimersByTimeAsync(15 * 60000)
    expect(state.paused.value).toBe(true)
    expect(get).toHaveBeenCalledTimes(181)
    doc.hidden = true
    doc.dispatchEvent(new Event('visibilitychange'))
    get.mockResolvedValue(response({ ...longLived, used_at: '2026-09-09T12:20:00Z', device_id: 'device-a' }))
    await vi.advanceTimersByTimeAsync(15 * 60000)
    expect(get).toHaveBeenCalledTimes(181)

    doc.hidden = false
    doc.dispatchEvent(new Event('visibilitychange'))
    await flush()
    expect(get).toHaveBeenCalledTimes(182)
    expect(state.status.value).toBe('used')
    expect(state.token.value?.device_id).toBe('device-a')
    doc.hidden = true
    doc.dispatchEvent(new Event('visibilitychange'))
    doc.hidden = false
    doc.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(30 * 60000)
    expect(get).toHaveBeenCalledTimes(182)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops after repeated errors without discarding the last known token', async () => {
    const state = start()
    await flush()
    get.mockRejectedValue(new Error('offline'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(state.paused.value).toBe(true)
    expect(state.error.value).toBe('tokens.detail.err_load')
    expect(state.token.value?.id).toBe(active.id)
    expect(get).toHaveBeenCalledTimes(4)
  })

  it('still reconciles at expiry after three transient errors pause periodic checks', async () => {
    get.mockResolvedValue(response({ ...active, expires_at: '2026-09-09T12:00:20Z' }))
    const state = start()
    await flush()
    get.mockRejectedValue(new Error('offline'))
    await vi.advanceTimersByTimeAsync(15000)
    expect(state.paused.value).toBe(true)
    expect(get).toHaveBeenCalledTimes(4)
    get.mockResolvedValue(response({ ...active, used_at: '2026-09-09T12:00:18Z', device_id: 'device-a' }))
    await vi.advanceTimersByTimeAsync(5000)
    expect(state.status.value).toBe('used')
    expect(state.error.value).toBe('')
    expect(state.token.value?.device_id).toBe('device-a')
    await vi.advanceTimersByTimeAsync(60000)
    expect(get).toHaveBeenCalledTimes(5)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('keeps an aborted final reconciliation pending when hidden during its request', async () => {
    get.mockResolvedValue(response({ ...active, expires_at: '2026-09-09T12:00:02Z' }))
    const state = start()
    await flush()
    let resolveFinal!: (value: ReturnType<typeof response>) => void
    get.mockImplementationOnce(() => new Promise(resolve => { resolveFinal = resolve }))
    await vi.advanceTimersByTimeAsync(2000)
    const finalSignal = get.mock.calls[1]?.[1]?.signal
    doc.hidden = true
    doc.dispatchEvent(new Event('visibilitychange'))
    expect(finalSignal?.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(60000)
    expect(get).toHaveBeenCalledTimes(2)
    get.mockResolvedValue(response({ ...active, used_at: '2026-09-09T12:00:01Z', device_id: 'device-a' }))
    doc.hidden = false
    doc.dispatchEvent(new Event('visibilitychange'))
    await flush()
    resolveFinal(response(active))
    await flush()
    expect(state.status.value).toBe('used')
    expect(state.token.value?.device_id).toBe('device-a')
    expect(get).toHaveBeenCalledTimes(3)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('reconciles on visibility before a throttled expiry timer can run', async () => {
    get.mockResolvedValue(response({ ...active, expires_at: '2026-09-09T12:00:02Z' }))
    const state = start()
    await flush()
    doc.hidden = true
    doc.dispatchEvent(new Event('visibilitychange'))
    vi.setSystemTime(new Date('2026-09-09T12:01:00Z'))
    let resolveFinal!: (value: ReturnType<typeof response>) => void
    get.mockImplementationOnce(() => new Promise(resolve => { resolveFinal = resolve }))
    doc.hidden = false
    doc.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(5000)
    expect(get).toHaveBeenCalledTimes(2)
    resolveFinal(response({ ...active, used_at: '2026-09-09T12:00:01Z', device_id: 'device-a' }))
    await flush()
    expect(state.status.value).toBe('used')
    expect(vi.getTimerCount()).toBe(0)
  })

  it('removes enrollment actions when a token is deleted elsewhere', async () => {
    const state = start()
    await flush()
    get.mockRejectedValue({ response: { status: 404 } })
    await vi.advanceTimersByTimeAsync(60000)
    expect(state.token.value).toBeNull()
    expect(state.error.value).toBe('tokens.detail.unavailable')
    expect(get).toHaveBeenCalledTimes(2)
  })

  it('aborts requests and ignores stale results on route changes and unmount', async () => {
    let resolveOld!: (value: ReturnType<typeof response>) => void
    get.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const id = ref('token-a')
    const state = start(id)
    const firstSignal = get.mock.calls[0]?.[1]?.signal
    id.value = 'token-b'
    get.mockResolvedValue(response({ ...active, id: 'token-b' }))
    await flush()
    resolveOld(response())
    await flush()
    expect(firstSignal?.aborted).toBe(true)
    expect(state.token.value?.id).toBe('token-b')
    scope.stop()
    await vi.advanceTimersByTimeAsync(60000)
    doc.dispatchEvent(new Event('visibilitychange'))
    expect(get).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })
})

describe('enrollment compatibility', () => {
  it('preserves the exact enrollment profile URL in local development', () => {
    vi.stubGlobal('window', { location: { origin: 'https://vidi.example' } })
    expect(profileUrl(active.token)).toBe('https://vidi.example/api/mdm/profile/manual_code-123')
  })
  it('uses the canonical Vidi origin regardless of the current page hostname', () => {
    vi.stubEnv('VITE_VIDI_ORIGIN', 'https://vidi.example.com')
    vi.stubGlobal('window', { location: { origin: 'https://panel.example.com' } })
    expect(profileUrl(active.token)).toBe('https://vidi.example.com/api/mdm/profile/manual_code-123')
  })
  it('gives use precedence over expiry and expires at the exact deadline', () => {
    const now = new Date(active.expires_at).getTime()
    expect(tokenStatus(active, now)).toBe('expired')
    expect(tokenStatus({ ...active, used_at: '2026-09-09T12:01:00Z' }, now)).toBe('used')
  })
  it('keeps the inclusive 1 minute to 1 week expiration range', () => {
    for (const minutes of [1, 15, 10080]) expect(validExpiration(minutes)).toBe(true)
    for (const minutes of [0, -1, 1.5, 10081, NaN]) expect(validExpiration(minutes)).toBe(false)
  })
})
