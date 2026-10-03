// @vitest-environment jsdom
import {beforeEach, afterEach, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import HomeView from './HomeView.vue'
import en from '../i18n/locales/en.json'
import {invalidateRefreshScope} from '../composables/useRefreshResource'
const {get, post, counts, feed, listeners} = vi.hoisted(() => ({get: vi.fn(), post: vi.fn(), counts: vi.fn(), feed: vi.fn(), listeners: new Map<string, Set<() => void>>()}))
vi.mock('../api', () => ({default: {get, post}}))
vi.mock('../stores/auth', () => ({useAuthStore: () => ({effectiveRole: 'teacher', user: {id: 'fixture'}})}))
vi.mock('../stores/ws', () => ({useWsStore: () => ({status: 'connected', on(topic: string, callback: () => void) {if (!listeners.has(topic)) listeners.set(topic, new Set()); listeners.get(topic)!.add(callback)}, off(topic: string, callback: () => void) {listeners.get(topic)?.delete(callback)}})}))
let wrapper: VueWrapper | undefined
const response = (data: unknown) => ({data: {data}})
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {resolve = resolvePromise; reject = rejectPromise})
  return {promise, resolve, reject}
}
function studentRows(count: number) {
  return Array.from({length: count}, (_, index) => ({id: `student-${index}`, name: `Student ${index}`, surname: 'Fixture'}))
}
function deviceRows(count: number) {
  return Array.from({length: count}, (_, index) => ({id: `device-${index}`, student_id: `student-${index}`, enrollment_status: 'enrolled', management_status: index === 0 ? 'offline' : 'online'}))
}
function defaultGet(url: string) {
  if (url.endsWith('/incidents/counts')) return counts()
  if (url.endsWith('/dns-logs')) return feed()
  if (url.endsWith('/dns-stats')) return Promise.resolve(response({total: 1, blocked: 0, top_domains: [], chart: {window: 'today', generated_at: new Date().toISOString(), activity: [], breakdown: []}}))
  return Promise.resolve(response([]))
}
beforeEach(() => {
  vi.useFakeTimers(); vi.clearAllMocks(); listeners.clear(); invalidateRefreshScope()
  Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  counts.mockResolvedValue(response({teacher: 7, dev: 0})); feed.mockResolvedValue(response({items: []}))
  get.mockImplementation(defaultGet)
})
afterEach(() => {wrapper?.unmount(); wrapper = undefined; invalidateRefreshScope(); vi.useRealTimers()})
function home() {
  wrapper = mount(HomeView, {global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})], stubs: {RouterLink: {template: '<a><slot/></a>'}, StudentScreenTimeCard: true, IncidentSummary: true, DnsActivityArea: true, UiIcon: true}}})
  return wrapper
}
it('shows unavailable counts after an initial error and recovers without an external event', async () => {
  counts.mockRejectedValueOnce(new Error('offline'))
  const view = home(); await vi.advanceTimersByTimeAsync(1000)
  expect(view.text()).toContain(en.app.data_stale)
  expect(view.find('.overview-status').exists()).toBe(false)
  await vi.advanceTimersByTimeAsync(5000)
  expect(counts).toHaveBeenCalledTimes(2)
  expect(view.find('.overview-status').text()).toContain('7 things need your attention')
  expect(post).not.toHaveBeenCalled()
})
it('bounds failed initial count reads and retains a visible error', async () => {
  counts.mockRejectedValue(new Error('offline'))
  const view = home(); await vi.advanceTimersByTimeAsync(120000)
  expect(counts).toHaveBeenCalledTimes(5)
  expect(view.text()).toContain(en.app.data_stale)
  view.unmount(); expect(vi.getTimerCount()).toBe(0)
})
it('defers hidden startup and repairs the history independently of successful statistics', async () => {
  Object.defineProperty(document, 'hidden', {value: true, configurable: true})
  const view = home(); await vi.advanceTimersByTimeAsync(30000); expect(get).not.toHaveBeenCalled()
  Object.defineProperty(document, 'hidden', {value: false, configurable: true}); document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(1000)
  feed.mockRejectedValueOnce(new Error('offline')).mockResolvedValue(response({items: [{id: 9, device_id: 'fixture', domain: 'recovered.example', queried_at: new Date().toISOString(), blocked: false}]}))
  for (const callback of listeners.get('resync_required') ?? []) callback()
  await vi.advanceTimersByTimeAsync(1000)
  expect(view.text()).toContain(en.app.data_stale)
  await vi.advanceTimersByTimeAsync(5000)
  expect(view.text()).toContain('recovered.example')
  expect(post).not.toHaveBeenCalled()
  view.unmount(); expect(vi.getTimerCount()).toBe(0)
})

it('shows the initial skeleton until the first workspace reads settle, then renders the dashboard', async () => {
  const students = deferred<ReturnType<typeof response>>()
  const devices = deferred<ReturnType<typeof response>>()
  get.mockImplementation((url: string) => {
    if (url.endsWith('/teacher/students')) return students.promise
    if (url.endsWith('/teacher/devices')) return devices.promise
    return defaultGet(url)
  })

  const view = home()
  expect(view.find('.skeleton').exists()).toBe(true)
  await vi.advanceTimersByTimeAsync(300)
  expect(view.find('.skeleton').exists()).toBe(true)

  students.resolve(response(studentRows(2)))
  devices.resolve(response(deviceRows(1)))
  await flushPromises()
  await view.vm.$nextTick()
  expect(view.find('.skeleton').exists()).toBe(false)
  expect(view.find('.overview-stats').exists()).toBe(true)
})

it('keeps the rendered dashboard visible during an automatic refresh and applies new values in place', async () => {
  let studentReads = 0
  let deviceReads = 0
  const studentRefresh = deferred<ReturnType<typeof response>>()
  const deviceRefresh = deferred<ReturnType<typeof response>>()
  get.mockImplementation((url: string) => {
    if (url.endsWith('/teacher/students')) {
      studentReads++
      return studentReads === 1 ? Promise.resolve(response(studentRows(1))) : studentRefresh.promise
    }
    if (url.endsWith('/teacher/devices')) {
      deviceReads++
      return deviceReads === 1 ? Promise.resolve(response(deviceRows(1))) : deviceRefresh.promise
    }
    return defaultGet(url)
  })

  const view = home()
  await vi.advanceTimersByTimeAsync(1000)
  await flushPromises()
  expect(view.findAll('.overview-stat strong')[0]!.text()).toBe('0')
  expect(view.find('.overview-stat .stat-footnote').text()).toBe('of 1 devices')

  for (const callback of listeners.get('reconcile') ?? []) callback()
  await vi.advanceTimersByTimeAsync(300)
  expect(studentReads).toBe(2)
  expect(deviceReads).toBe(2)
  expect(view.find('.skeleton').exists()).toBe(false)
  expect(view.findAll('.overview-stat strong')[0]!.text()).toBe('0')

  studentRefresh.resolve(response(studentRows(3)))
  deviceRefresh.resolve(response(deviceRows(2)))
  await flushPromises()
  await view.vm.$nextTick()
  expect(view.find('.skeleton').exists()).toBe(false)
  expect(view.findAll('.overview-stat strong')[0]!.text()).toBe('1')
  expect(view.find('.overview-stat .stat-footnote').text()).toBe('of 2 devices')
})

it('keeps the last dashboard values visible when a background refresh fails', async () => {
  let studentReads = 0
  let deviceReads = 0
  get.mockImplementation((url: string) => {
    if (url.endsWith('/teacher/students')) {
      studentReads++
      return studentReads === 1 ? Promise.resolve(response(studentRows(2))) : Promise.reject(new Error('students unavailable'))
    }
    if (url.endsWith('/teacher/devices')) {
      deviceReads++
      return deviceReads === 1 ? Promise.resolve(response(deviceRows(2))) : Promise.reject(new Error('devices unavailable'))
    }
    return defaultGet(url)
  })

  const view = home()
  await vi.advanceTimersByTimeAsync(1000)
  await flushPromises()
  for (const callback of listeners.get('resync_required') ?? []) callback()
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()

  expect(view.find('.skeleton').exists()).toBe(false)
  expect(view.findAll('.overview-stat strong')[0]!.text()).toBe('1')
  expect(view.find('.overview-stat .stat-footnote').text()).toBe('of 2 devices')
  expect(view.text()).toContain(en.app.data_stale)
})

it('shows one stale notice when several Home reads fail and clears it after an outage longer than the retry budget', async () => {
  let down = false
  get.mockImplementation((url: string) => {
    if (down && !url.endsWith('/dns-stats')) return Promise.reject(new Error('offline'))
    if (url.endsWith('/teacher/students')) return Promise.resolve(response(studentRows(2)))
    if (url.endsWith('/teacher/devices')) return Promise.resolve(response(deviceRows(2)))
    return defaultGet(url)
  })
  const view = home(); await vi.advanceTimersByTimeAsync(1000)
  down = true
  for (const callback of listeners.get('resync_required') ?? []) callback()
  await vi.advanceTimersByTimeAsync(120000)
  expect(view.text().split(en.app.data_stale).length - 1).toBe(1)
  expect(view.findAll('p[role="status"]').map(p => p.text())).not.toContain(en.app.not_available)
  down = false
  await vi.advanceTimersByTimeAsync(60000)
  expect(view.text()).not.toContain(en.app.data_stale)
  expect(view.findAll('.overview-stat strong')[0]!.text()).toBe('1')
  view.unmount(); expect(vi.getTimerCount()).toBe(0)
})
it('shows the most visited site for the selected window', async () => {
  get.mockImplementation((url: string) => {
    if (url.endsWith('/dns-stats')) return Promise.resolve(response({total: 9, blocked: 1, top_domains: [{domain: 'classroom.example', count: 6, blocked: 0}, {domain: 'other.example', count: 3, blocked: 1}], chart: {window: 'today', generated_at: new Date().toISOString(), activity: [], breakdown: []}}))
    return defaultGet(url)
  })
  const view = home(); await vi.advanceTimersByTimeAsync(1000); await flushPromises()
  expect(view.find('.stat-text').text()).toBe('classroom.example')
  expect(view.findAll('.overview-stat')[1]!.text()).toContain('6 visits')
})
