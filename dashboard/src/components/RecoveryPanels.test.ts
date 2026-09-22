// @vitest-environment jsdom
import {beforeEach, afterEach, expect, it, vi} from 'vitest'
import {mount, flushPromises, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import VpnRecoveryPanel from './VpnRecoveryPanel.vue'
import DnsRetryPanel from './DnsRetryPanel.vue'
import en from '../i18n/locales/en.json'
import {invalidateRefreshScope} from '../composables/useRefreshResource'
const api = vi.hoisted(() => ({get: vi.fn(), post: vi.fn()}))
vi.mock('../api', () => ({default: api}))
vi.mock('../stores/ws', () => ({useWsStore: () => ({on: vi.fn(), off: vi.fn()})}))
const wrappers: VueWrapper[] = []
function reply(data: unknown) { return {data: {data, meta: {server_time: new Date(Date.UTC(2026, 8, 22, 12) + performance.now()).toISOString()}}} }
const request = {id: 'fixture-request', status: 'requested', requested_at: '2026-09-22T12:00:00Z', expires_at: '2026-09-22T12:05:00Z', received_at: null, completed_at: null}
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(new Date('2026-09-22T12:00:00Z')); vi.resetAllMocks(); Object.defineProperty(document, 'hidden', {value: false, configurable: true}) })
afterEach(() => { wrappers.splice(0).forEach(w => w.unmount()); invalidateRefreshScope(); vi.useRealTimers() })
it.each([['vpn-recovery', VpnRecoveryPanel], ['dns-retry', DnsRetryPanel]] as const)('shares compact %s observation and fences pre-acceptance reads', async (family, component) => {
  let finish!: (value: unknown) => void
  api.get.mockReturnValueOnce(new Promise(resolve => { finish = resolve })).mockImplementation(async () => reply([request]))
  api.post.mockImplementation(async () => reply(request))
  for (let n = 0; n < 2; n++) wrappers.push(mount(component, {props: {deviceId: 'fixture', compact: true, degraded: true}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}}))
  await vi.advanceTimersByTimeAsync(300)
  expect(api.get).toHaveBeenCalledTimes(1)
  await wrappers[0]!.get('button').trigger('click'); await flushPromises()
  expect(api.post).toHaveBeenCalledExactlyOnceWith(`/teacher/devices/fixture/${family}`)
  finish(reply([])); await flushPromises()
  expect(wrappers[0]!.find('[role="status"]').exists()).toBe(true)
  await vi.advanceTimersByTimeAsync(300)
  expect(api.get).toHaveBeenCalledTimes(2)
  expect(wrappers[1]!.find('[role="status"]').exists()).toBe(true)
  wrappers[0]!.unmount()
  await vi.advanceTimersByTimeAsync(5000)
  expect(api.get).toHaveBeenCalledTimes(3)
  expect(api.post).toHaveBeenCalledTimes(1)
  wrappers[1]!.unmount(); expect(vi.getTimerCount()).toBe(0)
})
it('does not read a compact panel mounted hidden until visible', async () => {
  Object.defineProperty(document, 'hidden', {value: true, configurable: true})
  api.get.mockImplementation(async () => reply([]))
  wrappers.push(mount(DnsRetryPanel, {props: {deviceId: 'fixture', compact: true, degraded: true}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}}))
  await vi.advanceTimersByTimeAsync(30000); expect(api.get).not.toHaveBeenCalled()
  Object.defineProperty(document, 'hidden', {value: false, configurable: true}); document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(300); expect(api.get).toHaveBeenCalledTimes(1)
})

function panel(component: typeof VpnRecoveryPanel | typeof DnsRetryPanel, compact = true) {
  const wrapper = mount(component, {props: {deviceId: 'fixture', compact, degraded: true, health: {capability_version: 2} as never}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}})
  wrappers.push(wrapper)
  return wrapper
}
it.each([VpnRecoveryPanel, DnsRetryPanel])('recovers an initial malformed history and clears only its read warning', async component => {
  api.get.mockResolvedValueOnce(reply({malformed: true})).mockImplementation(async () => reply([]))
  const wrapper = panel(component)
  await vi.advanceTimersByTimeAsync(300)
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  await vi.advanceTimersByTimeAsync(5000)
  expect(api.get).toHaveBeenCalledTimes(2)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(api.post).not.toHaveBeenCalled()
})
it.each([VpnRecoveryPanel, DnsRetryPanel])('bounds all-failing initial history recovery', async component => {
  api.get.mockRejectedValue(new Error('offline'))
  const wrapper = panel(component)
  await vi.advanceTimersByTimeAsync(120000)
  expect(api.get).toHaveBeenCalledTimes(5)
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  expect(api.post).not.toHaveBeenCalled()
  expect(vi.getTimerCount()).toBe(0)
})
it.each([[VpnRecoveryPanel, false], [VpnRecoveryPanel, true], [DnsRetryPanel, false], [DnsRetryPanel, true]] as const)('advances terminal cooldown without another read (%s compact=%s)', async (component, compact) => {
  const terminal = {...request, status: 'recovered', completed_at: '2026-09-22T12:00:05Z'}
  api.get.mockImplementation(async () => reply([terminal]))
  const wrapper = panel(component, compact)
  await vi.advanceTimersByTimeAsync(300)
  expect(wrapper.get('button').attributes('disabled')).toBeDefined()
  vi.setSystemTime(new Date('2040-01-01'))
  await vi.advanceTimersByTimeAsync(60000)
  expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
  expect(api.get).toHaveBeenCalledTimes(1)
  expect(api.post).not.toHaveBeenCalled()
})
