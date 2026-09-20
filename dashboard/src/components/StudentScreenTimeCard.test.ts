// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import StudentScreenTimeCard from './StudentScreenTimeCard.vue'
import en from '../i18n/locales/en.json'
import {useWsStore} from '../stores/ws'

const api = vi.hoisted(() => ({get: vi.fn(), post: vi.fn()}))
const ws = vi.hoisted(() => ({on: vi.fn(), off: vi.fn(), status: 'disconnected'}))
vi.mock('../api', () => ({default: api}))
vi.mock('../stores/ws', async () => {
  const {reactive} = await import('vue')
  const store = reactive(ws)
  return {useWsStore: () => store}
})

const wrappers: VueWrapper[] = []
const SUMMARY_URL = '/teacher/overview/screen-time'

type TestWindow = 'today' | '7d' | '30d'
interface SummaryOverrides {
  average_ms?: number
  reporting_students?: number
  total_students?: number
  eligible_devices?: number
  categories?: {id: string; average_ms: number; share: number}[]
  pending_requests?: number
  timezone?: string
  generated_at?: string
}

function aggregate(overrides: SummaryOverrides = {}, window: TestWindow = 'today') {
  return {data: {data: {
    window,
    timezone: overrides.timezone ?? 'Europe/Istanbul',
    generated_at: overrides.generated_at ?? '2026-09-10T12:00:00Z',
    average_ms: overrides.average_ms ?? 3_600_000,
    coverage: {
      reporting_students: overrides.reporting_students ?? 2,
      total_students: overrides.total_students ?? 3,
      eligible_devices: overrides.eligible_devices ?? 2,
    },
    categories: overrides.categories ?? [{id: 'social', average_ms: 3_600_000, share: 1}],
    pending_requests: overrides.pending_requests ?? 0,
  }}}
}
function mixedCategories(window: TestWindow = 'today') {
  return aggregate({categories: [
    {id: 'audio', average_ms: 1_200_000, share: 1 / 3},
    {id: 'social', average_ms: 2_400_000, share: 2 / 3},
  ], average_ms: 3_600_000}, window)
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return {promise, resolve, reject}
}
function summaryCalls() { return api.get.mock.calls.filter(call => call[0] === SUMMARY_URL).length }

beforeEach(() => {
  vi.resetAllMocks()
  ws.status = 'disconnected'
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-09-10T12:00:00Z'))
  api.get.mockResolvedValue(aggregate())
  api.post.mockResolvedValue({data: {data: {pending: 0}}})
})
afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  vi.useRealTimers()
  Object.defineProperty(document, 'hidden', {value: false, configurable: true})
})

async function render(props: {window?: TestWindow} = {}) {
  const wrapper = mount(StudentScreenTimeCard, {
    props,
    global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]},
  })
  wrappers.push(wrapper)
  await flushPromises()
  return wrapper
}
function resultHandler() {
  const call = ws.on.mock.calls.find(call => call[0] === 'screen_time_result')
  return (call?.[1] ?? (() => {})) as () => void
}
function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', {value: hidden, configurable: true})
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('overview screen time', () => {
  it('uses one aggregate read and never fans out per device', async () => {
    await render()
    expect(api.get).toHaveBeenCalledWith(SUMMARY_URL, expect.objectContaining({params: {window: 'today'}}))
    expect(api.get.mock.calls.every(call => call[0] === SUMMARY_URL)).toBe(true)
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/teacher/overview/usage-refresh', undefined, {timeout: 15_000})
    const urls = [...api.get.mock.calls, ...api.post.mock.calls].map(call => String(call[0]))
    expect(urls.some(url => url.includes('media'))).toBe(false)
    expect(urls.some(url => url.includes('/teacher/devices'))).toBe(false)
  })

  it('renders the aggregate summary and coverage without waiting for the collection POST', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.text()).toContain('2 of 3 students')
    expect(wrapper.text()).toContain('Refreshing…')
    expect(api.get).toHaveBeenCalledTimes(1)
  })

  it('coalesces result events, keeps one read in flight, and allows only one trailing read', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    await render()
    expect(summaryCalls()).toBe(1)
    const handler = resultHandler()
    const first = deferred<ReturnType<typeof aggregate>>()
    api.get.mockReturnValue(first.promise)
    handler(); handler(); handler()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(2)
    handler(); handler()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(2)
    const second = deferred<ReturnType<typeof aggregate>>()
    api.get.mockReturnValue(second.promise)
    first.resolve(aggregate())
    await flushPromises()
    expect(summaryCalls()).toBe(3)
    handler()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(3)
    second.resolve(aggregate())
    await flushPromises()
  })

  it('does not postpone the coalescing timer forever under a continuous event stream', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    await render()
    const handler = resultHandler()
    for (let i = 0; i < 10; i++) {
      handler()
      await vi.advanceTimersByTimeAsync(100)
    }
    expect(summaryCalls()).toBeGreaterThan(1)
  })

  it('keeps bounded fallback polling while collection is pending and stops on a post-collection zero', async () => {
    api.post.mockResolvedValue({data: {data: {pending: 2}}})
    api.get.mockResolvedValue(aggregate({pending_requests: 1}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(300)
    const callsWhilePending = summaryCalls()
    await vi.advanceTimersByTimeAsync(5_000)
    expect(summaryCalls()).toBeGreaterThan(callsWhilePending)
    expect(wrapper.text()).toContain('Refreshing…')
    api.get.mockResolvedValue(aggregate({pending_requests: 0}))
    await vi.advanceTimersByTimeAsync(5_000)
    const callsAfterZero = summaryCalls()
    await vi.advanceTimersByTimeAsync(20_000)
    expect(summaryCalls()).toBe(callsAfterZero)
    expect(wrapper.text()).not.toContain('Refreshing…')
  })

  it('does not let an initial pre-collection zero suppress bounded status checks', async () => {
    const collection = deferred<{data: {data: {pending: number}}}>()
    api.post.mockReturnValue(collection.promise)
    api.get.mockResolvedValue(aggregate({pending_requests: 0}))
    const wrapper = await render()
    expect(summaryCalls()).toBe(1)
    await vi.advanceTimersByTimeAsync(5_000)
    expect(summaryCalls()).toBeGreaterThan(1)
    expect(wrapper.text()).toContain('Refreshing…')
    collection.resolve({data: {data: {pending: 2}}})
    await flushPromises()
    // The collection boundary is now known; one coalesced status read resolves
    // the earlier zero before observation ends.
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBeGreaterThan(2)
  })

  it('performs a bounded recovery read when the collection response is lost without re-posting', async () => {
    api.post.mockRejectedValue(new Error('timeout'))
    api.get.mockResolvedValue(aggregate({pending_requests: 1}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBeGreaterThan(1)
    expect(api.post).toHaveBeenCalledTimes(1)
    api.get.mockResolvedValue(aggregate({pending_requests: 0}))
    await vi.advanceTimersByTimeAsync(5_000)
    const settled = summaryCalls()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(summaryCalls()).toBe(settled)
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(api.post).toHaveBeenCalledTimes(1)
  })

  it('bounds collection observation at sixty seconds even while requests stay pending', async () => {
    api.post.mockResolvedValue({data: {data: {pending: 5}}})
    api.get.mockResolvedValue(aggregate({pending_requests: 5}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(300)
    await vi.advanceTimersByTimeAsync(54_000)
    expect(wrapper.text()).toContain('Refreshing…')
    await vi.advanceTimersByTimeAsync(6_000)
    expect(wrapper.text()).not.toContain('Refreshing…')
    const calls = summaryCalls()
    await vi.advanceTimersByTimeAsync(30_000)
    expect(summaryCalls()).toBe(calls)
  })

  it('clears the previous window immediately and ignores stale responses', async () => {
    const wrapper = await render()
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    const stale = deferred<ReturnType<typeof aggregate>>()
    const fresh = deferred<ReturnType<typeof aggregate>>()
    api.get.mockReturnValueOnce(stale.promise).mockReturnValueOnce(fresh.promise)
    await wrapper.get('.screen-time-footer button').trigger('click')
    await wrapper.setProps({window: '7d'})
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
    stale.resolve(aggregate({average_ms: 9_000_000}))
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(SUMMARY_URL, expect.objectContaining({params: {window: '7d'}}))
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
    fresh.resolve(aggregate({average_ms: 7_200_000}, '7d'))
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
    expect(wrapper.get('.today-badge').text()).toBe('7 Days')
  })

  it('keeps transient failures with an honest indication and clears data on authorization denial', async () => {
    const wrapper = await render()
    api.get.mockRejectedValue(new Error('unavailable'))
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.text()).toContain('Some devices could not be loaded.')
    api.get.mockRejectedValue({isAxiosError: true, response: {status: 403}})
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
    expect(wrapper.text()).toContain('Screen time could not be loaded. Try again.')
  })

  it('shows an empty state with zero observations and a real error for failed reads', async () => {
    api.get.mockResolvedValue(aggregate({reporting_students: 0, average_ms: 0, categories: []}))
    const wrapper = await render()
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
    expect(wrapper.text()).toContain('No screen-time reports for this period.')
    api.get.mockRejectedValue(new Error('unavailable'))
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Screen time could not be loaded. Try again.')
  })

  it('reconciles once after a websocket reconnect without another push', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    await render()
    expect(api.get).toHaveBeenCalledTimes(1)
    useWsStore().status = 'connected'
    await flushPromises()
    await vi.advanceTimersByTimeAsync(300)
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(api.get.mock.calls.every(call => call[0] === SUMMARY_URL)).toBe(true)
    expect(api.post).toHaveBeenCalledTimes(1)
  })

  it('unmounts without leaving timers, subscriptions, or requests behind', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    const handler = resultHandler()
    const calls = summaryCalls()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(summaryCalls()).toBe(calls)
    expect(ws.off).toHaveBeenCalledWith('screen_time_result', handler)
  })

  it('previews hovered sectors and legend rows, then restores the total', async () => {
    api.get.mockResolvedValue(mixedCategories())
    const wrapper = await render()
    const sectors = wrapper.findAll('.screen-time-segment')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    await sectors[0]!.trigger('pointerenter')
    expect(wrapper.get('.ring-label').text()).toContain('20mAudio · 33%')
    expect(sectors[1]!.classes()).toContain('is-muted')
    await sectors[0]!.trigger('pointerleave')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    await wrapper.findAll('.category-button')[1]!.trigger('pointerenter')
    expect(wrapper.get('.ring-label').text()).toContain('40mSocial · 67%')
    await wrapper.findAll('.category-button')[1]!.trigger('pointerleave')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
  })

  it('pins category selection across hover and clears it on a second click or reset', async () => {
    api.get.mockResolvedValue(mixedCategories())
    const wrapper = await render()
    const sectors = wrapper.findAll('.screen-time-segment')
    await sectors[0]!.trigger('click')
    expect(sectors[0]!.attributes('aria-pressed')).toBe('true')
    expect(wrapper.findAll('.category-button')[0]!.attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('.screen-time-selection').text()).toContain('Selected: Audio')
    await sectors[1]!.trigger('pointerenter')
    expect(wrapper.get('.ring-label strong').text()).toBe('40m')
    await sectors[1]!.trigger('pointerleave')
    expect(wrapper.get('.ring-label strong').text()).toBe('20m')
    await sectors[0]!.trigger('click')
    expect(sectors[0]!.attributes('aria-pressed')).toBe('false')
    await wrapper.findAll('.category-button')[1]!.trigger('click')
    expect(sectors[1]!.attributes('aria-pressed')).toBe('true')
    await wrapper.get('.screen-time-selection button').trigger('click')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.find('.screen-time-selection button').exists()).toBe(false)
  })

  it('supports keyboard focus, Enter, Space and Escape', async () => {
    api.get.mockResolvedValue(mixedCategories())
    const wrapper = await render()
    const sector = wrapper.get('.screen-time-segment')
    await sector.trigger('focus')
    expect(wrapper.get('.ring-label strong').text()).toBe('20m')
    await sector.trigger('keydown', {key: 'Enter'})
    await sector.trigger('blur')
    expect(sector.attributes('aria-pressed')).toBe('true')
    expect(sector.classes()).toContain('is-highlighted')
    await sector.trigger('keydown', {key: ' '})
    expect(sector.attributes('aria-pressed')).toBe('false')
    await sector.trigger('keydown', {key: 'Enter'})
    await sector.trigger('keydown', {key: 'Escape'})
    expect(sector.attributes('aria-pressed')).toBe('false')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
  })

  it('clears unavailable selections after refresh and omits zero-usage categories', async () => {
    api.get.mockResolvedValue(mixedCategories())
    const wrapper = await render()
    await wrapper.get('.screen-time-segment').trigger('click')
    expect(wrapper.findAll('.category-button')).toHaveLength(2)
    api.get.mockResolvedValue(aggregate())
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.find('.screen-time-selection button').exists()).toBe(false)
    expect(wrapper.findAll('.screen-time-segment')).toHaveLength(1)
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
  })

  it('rejects malformed aggregate payloads without clearing data or observation', async () => {
    api.post.mockResolvedValue({data: {data: {pending: 2}}})
    api.get.mockResolvedValue(aggregate({pending_requests: 1}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(300)
    const beforeMalformed = summaryCalls()
    api.get.mockResolvedValue({data: {data: {}}})
    await vi.advanceTimersByTimeAsync(5_000)
    expect(summaryCalls()).toBeGreaterThan(beforeMalformed)
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.text()).toContain('Some devices could not be loaded.')
    // An array-valued payload is rejected the same way and keeps prior state.
    api.get.mockResolvedValue({data: {data: []}})
    await vi.advanceTimersByTimeAsync(5_000)
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.text()).toContain('Some devices could not be loaded.')
    const afterMalformed = summaryCalls()
    api.get.mockResolvedValue(aggregate({pending_requests: 1}))
    await vi.advanceTimersByTimeAsync(5_000)
    expect(summaryCalls()).toBeGreaterThan(afterMalformed)
  })

  it('rejects an aggregate for a different window and a structurally invalid empty result stays an error', async () => {
    api.get.mockResolvedValue(aggregate({}, 'today'))
    const wrapper = await render({window: '7d'})
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
    expect(wrapper.text()).toContain('Screen time could not be loaded. Try again.')
    api.get.mockResolvedValue({data: {data: {}}})
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Screen time could not be loaded. Try again.')
    expect(wrapper.text()).not.toContain('No screen-time reports for this period.')
  })

  it('accepts a valid all-zero result after a malformed response', async () => {
    api.get.mockResolvedValue({data: {data: {}}})
    const wrapper = await render()
    expect(wrapper.text()).toContain('Screen time could not be loaded. Try again.')
    api.get.mockResolvedValue(aggregate({reporting_students: 0, average_ms: 0, categories: [], pending_requests: 0}))
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('No screen-time reports for this period.')
    expect(wrapper.text()).not.toContain('Screen time could not be loaded.')
  })
})

describe('visibility handling', () => {
  it('reconciles on visibility return even after a settled zero-pending collection', async () => {
    api.get.mockResolvedValue(aggregate({pending_requests: 0}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(300)
    const before = summaryCalls()
    expect(wrapper.text()).not.toContain('Refreshing…')
    setHidden(true)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(summaryCalls()).toBe(before)
    api.get.mockResolvedValue(aggregate({pending_requests: 0, average_ms: 7_200_000}))
    setHidden(false)
    await flushPromises()
    expect(summaryCalls()).toBe(before + 1)
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
  })

  it('folds a hidden result-event burst into one reconciliation', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    const handler = resultHandler()
    setHidden(true)
    for (let i = 0; i < 5; i++) handler()
    await vi.advanceTimersByTimeAsync(5_000)
    expect(summaryCalls()).toBe(1)
    api.get.mockResolvedValue(aggregate({average_ms: 7_200_000}))
    setHidden(false)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(2)
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(2)
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
  })

  it('defers a hidden reconnect into a single reconciliation', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    await render()
    setHidden(true)
    useWsStore().status = 'connected'
    await flushPromises()
    await vi.advanceTimersByTimeAsync(5_000)
    expect(summaryCalls()).toBe(1)
    setHidden(false)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(2)
  })

  it('prevents an in-flight read trailing refresh from launching hidden reads', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    await render()
    const handler = resultHandler()
    const first = deferred<ReturnType<typeof aggregate>>()
    api.get.mockReturnValue(first.promise)
    handler()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(2)
    handler()
    await vi.advanceTimersByTimeAsync(300)
    setHidden(true)
    first.resolve(aggregate())
    await flushPromises()
    expect(summaryCalls()).toBe(2)
    setHidden(false)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(3)
  })

  it('reconciles after visibility return past the deadline without posting again', async () => {
    api.post.mockResolvedValue({data: {data: {pending: 2}}})
    api.get.mockResolvedValue(aggregate({pending_requests: 2}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(61_000)
    expect(wrapper.text()).not.toContain('Refreshing…')
    const before = summaryCalls()
    setHidden(true)
    await vi.advanceTimersByTimeAsync(10_000)
    setHidden(false)
    await flushPromises()
    expect(summaryCalls()).toBe(before + 1)
    expect(api.post).toHaveBeenCalledTimes(1)
    const afterReturn = summaryCalls()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(summaryCalls()).toBe(afterReturn)
    expect(wrapper.text()).not.toContain('Refreshing…')
  })
})

describe('school-day rollover', () => {
  it('refreshes at the school-local midnight rather than the browser midnight', async () => {
    vi.setSystemTime(new Date('2026-09-10T20:59:30Z'))
    api.get.mockResolvedValueOnce(aggregate({average_ms: 3_600_000, generated_at: '2026-09-10T20:00:00Z'}))
    api.get.mockResolvedValue(aggregate({average_ms: 7_200_000, generated_at: '2026-09-10T21:00:05Z'}))
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    await vi.advanceTimersByTimeAsync(32_000)
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
  })

  for (const window of ['7d', '30d'] as const) {
    it(`refreshes ${window} at the school-local midnight`, async () => {
      vi.setSystemTime(new Date('2026-09-10T20:59:30Z'))
      api.get.mockResolvedValueOnce(aggregate({average_ms: 1_200_000, generated_at: '2026-09-10T20:00:00Z'}, window))
      api.get.mockResolvedValue(aggregate({average_ms: 2_400_000, generated_at: '2026-09-10T21:00:05Z'}, window))
      api.post.mockReturnValue(new Promise(() => {}))
      const wrapper = await render({window})
      expect(wrapper.get('.ring-label strong').text()).toBe('20m')
      await vi.advanceTimersByTimeAsync(32_000)
      await flushPromises()
      expect(wrapper.get('.ring-label strong').text()).toBe('40m')
    })
  }

  it('crosses a daylight-saving school midnight', async () => {
    vi.setSystemTime(new Date('2026-03-08T04:59:30Z'))
    api.get.mockResolvedValueOnce(aggregate({average_ms: 600_000, timezone: 'America/New_York', generated_at: '2026-03-08T04:00:00Z'}))
    api.get.mockResolvedValue(aggregate({average_ms: 1_800_000, timezone: 'America/New_York', generated_at: '2026-03-08T05:00:05Z'}))
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    expect(wrapper.get('.ring-label strong').text()).toBe('10m')
    await vi.advanceTimersByTimeAsync(32_000)
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('30m')
  })

  it('defers a school-midnight refresh until visibility returns', async () => {
    vi.setSystemTime(new Date('2026-09-10T20:59:30Z'))
    api.get.mockResolvedValueOnce(aggregate({average_ms: 3_600_000, generated_at: '2026-09-10T20:00:00Z'}))
    api.get.mockResolvedValue(aggregate({average_ms: 7_200_000, generated_at: '2026-09-10T21:00:05Z'}))
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    setHidden(true)
    await vi.advanceTimersByTimeAsync(40_000)
    expect(summaryCalls()).toBe(1)
    setHidden(false)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(300)
    expect(summaryCalls()).toBe(2)
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
  })

  it('does not present a previous-period result as current after midnight', async () => {
    // The request starts before midnight and the server answers with the old
    // period; the card must re-read instead of finalizing yesterday under Today.
    vi.setSystemTime(new Date('2026-09-10T20:59:59.900Z'))
    const straddling = deferred<ReturnType<typeof aggregate>>()
    api.get.mockReturnValueOnce(straddling.promise)
    api.get.mockResolvedValue(aggregate({average_ms: 7_200_000, generated_at: '2026-09-10T21:00:01Z'}))
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(200)
    vi.setSystemTime(new Date('2026-09-10T21:00:00.200Z'))
    straddling.resolve(aggregate({average_ms: 3_600_000, generated_at: '2026-09-10T20:59:59.800Z'}))
    await flushPromises()
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
  })
})

describe('collection failure reporting', () => {
  it('keeps an honest warning when the collection response is lost while cached reads succeed', async () => {
    api.post.mockRejectedValue(new Error('timeout'))
    api.get.mockResolvedValue(aggregate({pending_requests: 0}))
    const wrapper = await render()
    await vi.advanceTimersByTimeAsync(300)
    expect(wrapper.get('.collection-warning').text()).toContain('could not be confirmed')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(summaryCalls()).toBeGreaterThan(1)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(wrapper.get('.collection-warning').text()).toContain('could not be confirmed')
    expect(api.post).toHaveBeenCalledTimes(1)
  })

  it('reports a partial collection failure separately from a successful cached read', async () => {
    api.post.mockResolvedValue({data: {data: {requested: 1, pending: 2, failed: 1}}})
    api.get.mockResolvedValue(aggregate({pending_requests: 2}))
    const wrapper = await render()
    await flushPromises()
    expect(wrapper.get('.collection-warning').text()).toContain('could not be submitted')
    api.get.mockResolvedValue(aggregate({pending_requests: 0}))
    await vi.advanceTimersByTimeAsync(5_000)
    expect(wrapper.get('.collection-warning').text()).toContain('could not be submitted')
    expect(wrapper.text()).not.toContain('Refreshing…')
  })

  it('does not use a zero pending count alone to clear a lost collection response', async () => {
    api.post.mockRejectedValue(new Error('timeout'))
    api.get.mockResolvedValue(aggregate({pending_requests: 2}))
    const wrapper = await render()
    await flushPromises()
    expect(wrapper.get('.collection-warning').text()).toContain('could not be confirmed')
    await vi.advanceTimersByTimeAsync(300)
    expect(wrapper.get('.collection-warning').text()).toContain('could not be confirmed')
    api.get.mockResolvedValue(aggregate({average_ms: 7_200_000, pending_requests: 0}))
    await vi.advanceTimersByTimeAsync(5_000)
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
    expect(wrapper.get('.collection-warning').text()).toContain('could not be confirmed')
    expect(api.post).toHaveBeenCalledTimes(1)
  })
})