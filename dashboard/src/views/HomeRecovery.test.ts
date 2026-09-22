// @vitest-environment jsdom
import {beforeEach, afterEach, expect, it, vi} from 'vitest'
import {mount, type VueWrapper} from '@vue/test-utils'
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
beforeEach(() => {
  vi.useFakeTimers(); vi.clearAllMocks(); listeners.clear(); invalidateRefreshScope()
  Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  counts.mockResolvedValue(response({teacher: 7, dev: 0})); feed.mockResolvedValue(response({items: []}))
  get.mockImplementation((url: string) => {
    if (url.endsWith('/incidents/counts')) return counts()
    if (url.endsWith('/dns-logs')) return feed()
    if (url.endsWith('/dns-stats')) return Promise.resolve(response({total: 1, blocked: 0, top_domains: [], chart: {window: 'today', generated_at: new Date().toISOString(), activity: [], breakdown: []}}))
    return Promise.resolve(response([]))
  })
})
afterEach(() => {wrapper?.unmount(); wrapper = undefined; invalidateRefreshScope(); vi.useRealTimers()})
function home() {
  wrapper = mount(HomeView, {global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})], stubs: {RouterLink: {template: '<a><slot/></a>'}, StudentScreenTimeCard: true, IncidentSummary: true, DnsActivityArea: true, UiIcon: true}}})
  return wrapper
}
it('shows unavailable counts after an initial error and recovers without an external event', async () => {
  counts.mockRejectedValueOnce(new Error('offline'))
  const view = home(); await vi.advanceTimersByTimeAsync(1000)
  expect(view.text()).toContain(en.app.not_available)
  await vi.advanceTimersByTimeAsync(5000)
  expect(counts).toHaveBeenCalledTimes(2)
  expect(view.findAll('.overview-stat strong')[2]!.text()).toBe('7')
  expect(post).not.toHaveBeenCalled()
})
it('bounds failed initial count reads and retains a visible error', async () => {
  counts.mockRejectedValue(new Error('offline'))
  const view = home(); await vi.advanceTimersByTimeAsync(120000)
  expect(counts).toHaveBeenCalledTimes(5)
  expect(view.text()).toContain(en.app.not_available)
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
