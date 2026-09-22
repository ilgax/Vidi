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
const request = {id: 'fixture-request', status: 'requested', requested_at: '2026-09-22T12:00:00Z', expires_at: '2026-09-22T12:05:00Z', received_at: null, completed_at: null}
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(new Date('2026-09-22T12:00:00Z')); vi.resetAllMocks(); Object.defineProperty(document, 'hidden', {value: false, configurable: true}) })
afterEach(() => { wrappers.splice(0).forEach(w => w.unmount()); invalidateRefreshScope(); vi.useRealTimers() })
it.each([['vpn-recovery', VpnRecoveryPanel], ['dns-retry', DnsRetryPanel]] as const)('shares compact %s observation and fences pre-acceptance reads', async (family, component) => {
  let finish!: (value: unknown) => void
  api.get.mockReturnValueOnce(new Promise(resolve => { finish = resolve })).mockResolvedValue({data: {data: [request]}})
  api.post.mockResolvedValue({data: {data: request}})
  for (let n = 0; n < 2; n++) wrappers.push(mount(component, {props: {deviceId: 'fixture', compact: true, degraded: true}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}}))
  await vi.advanceTimersByTimeAsync(300)
  expect(api.get).toHaveBeenCalledTimes(1)
  await wrappers[0]!.get('button').trigger('click'); await flushPromises()
  expect(api.post).toHaveBeenCalledExactlyOnceWith(`/teacher/devices/fixture/${family}`)
  finish({data: {data: []}}); await flushPromises()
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
  api.get.mockResolvedValue({data: {data: []}})
  wrappers.push(mount(DnsRetryPanel, {props: {deviceId: 'fixture', compact: true, degraded: true}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}}))
  await vi.advanceTimersByTimeAsync(30000); expect(api.get).not.toHaveBeenCalled()
  Object.defineProperty(document, 'hidden', {value: false, configurable: true}); document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(300); expect(api.get).toHaveBeenCalledTimes(1)
})
