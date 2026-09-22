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
const history = vi.fn()
const operationID = 'op_00000000000000000000000000000001'
let operations: unknown[] = []
function reply(data: unknown) { return {data: {data, meta: {server_time: new Date(Date.UTC(2026, 8, 22, 12) + performance.now()).toISOString()}}} }
const request = {id: 'fixture-request', status: 'requested', requested_at: '2026-09-22T12:00:00Z', expires_at: '2026-09-22T12:05:00Z', received_at: null, completed_at: null}
const operationGets = () => api.get.mock.calls.filter(([url]) => url.endsWith('/operations')).length
beforeEach(() => {
  vi.useFakeTimers(); vi.setSystemTime(new Date('2026-09-22T12:00:00Z')); vi.resetAllMocks(); operations = []
  Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  history.mockImplementation(async () => reply([]))
  api.get.mockImplementation(async (url: string) => url.endsWith('/operations') ? reply({active: operations, items: [], next_cursor: ''}) : history(url))
})
afterEach(() => { wrappers.splice(0).forEach(w => w.unmount()); invalidateRefreshScope(); vi.useRealTimers() })
function panel(component: typeof VpnRecoveryPanel | typeof DnsRetryPanel, compact = true) {
  const wrapper = mount(component, {props: {deviceId: 'fixture', compact, degraded: true, health: {capability_version: 2} as never}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}})
  wrappers.push(wrapper)
  return wrapper
}
it.each([['vpn-recovery', VpnRecoveryPanel], ['dns-retry', DnsRetryPanel]] as const)('shares compact %s observation and fences pre-acceptance reads', async (family, component) => {
  let finish!: (value: unknown) => void
  history.mockReturnValueOnce(new Promise(resolve => { finish = resolve })).mockImplementation(async () => reply([request]))
  api.post.mockImplementation(async () => {
    operations = [{protocol_version: 1, operation_id: operationID, kind: family.replace('-', '_'), device_id: 'fixture', version: 1, state: 'waiting_for_device', terminal: false, evidence: 'none', accepted_at: request.requested_at, updated_at: request.requested_at, expires_at: request.expires_at}]
    const response = reply(request)
    return {data: {...response.data, meta: {...response.data.meta, operation: {operation_id: operationID}}}}
  })
  const first = panel(component), second = panel(component)
  await vi.advanceTimersByTimeAsync(300)
  expect(history).toHaveBeenCalledTimes(1); expect(operationGets()).toBe(1)
  await first.get('button').trigger('click'); await flushPromises()
  expect(api.post).toHaveBeenCalledExactlyOnceWith(`/teacher/devices/fixture/${family}`, undefined, {headers: {'Idempotency-Key': expect.stringMatching(/^[0-9a-f-]{36}$/)}})
  finish(reply([])); await flushPromises(); await vi.advanceTimersByTimeAsync(600)
  expect(history).toHaveBeenCalledTimes(2)
  expect(second.find('[role="status"]').exists()).toBe(true)
  first.unmount(); const count = operationGets()
  await vi.advanceTimersByTimeAsync(5000)
  expect(operationGets()).toBe(count + 1)
  expect(history).toHaveBeenCalledTimes(2) // unchanged operation versions do not reload history
  expect(api.post).toHaveBeenCalledTimes(1)
  second.unmount(); expect(vi.getTimerCount()).toBe(0)
})
it('does not read a compact panel mounted hidden until visible', async () => {
  Object.defineProperty(document, 'hidden', {value: true, configurable: true})
  history.mockRejectedValueOnce(new Error('offline')).mockImplementation(async () => reply([]))
  panel(DnsRetryPanel)
  await vi.advanceTimersByTimeAsync(30000); expect(api.get).not.toHaveBeenCalled()
  Object.defineProperty(document, 'hidden', {value: false, configurable: true}); document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(300); expect(history).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(5000); expect(history).toHaveBeenCalledTimes(2)
})
it.each([VpnRecoveryPanel, DnsRetryPanel])('recovers an initial malformed history and clears its read warning', async component => {
  history.mockResolvedValueOnce(reply({malformed: true})).mockImplementation(async () => reply([]))
  const wrapper = panel(component)
  await vi.advanceTimersByTimeAsync(300)
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  await vi.advanceTimersByTimeAsync(5000)
  expect(history).toHaveBeenCalledTimes(2)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  expect(api.post).not.toHaveBeenCalled()
})
it.each([VpnRecoveryPanel, DnsRetryPanel])('bounds all-failing initial history recovery', async component => {
  history.mockRejectedValue(new Error('offline'))
  const wrapper = panel(component)
  await vi.advanceTimersByTimeAsync(120000)
  expect(history).toHaveBeenCalledTimes(5)
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  expect(api.post).not.toHaveBeenCalled()
  expect(vi.getTimerCount()).toBe(0)
})
it.each([[VpnRecoveryPanel, false], [VpnRecoveryPanel, true], [DnsRetryPanel, false], [DnsRetryPanel, true]] as const)('advances terminal cooldown without another read (%s compact=%s)', async (component, compact) => {
  const terminal = {...request, status: 'recovered', completed_at: '2026-09-22T12:00:05Z'}
  history.mockImplementation(async () => reply([terminal]))
  const wrapper = panel(component, compact)
  await vi.advanceTimersByTimeAsync(300)
  expect(wrapper.get('button').attributes('disabled')).toBeDefined()
  vi.setSystemTime(new Date('2040-01-01'))
  await vi.advanceTimersByTimeAsync(60000)
  expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
  expect(history).toHaveBeenCalledTimes(1); expect(operationGets()).toBe(1)
  expect(api.post).not.toHaveBeenCalled()
})
it.each([401, 403, 404])('stops unauthorized history recovery (%s)', async status => {
  history.mockRejectedValue({response: {status}})
  const wrapper = panel(DnsRetryPanel)
  await vi.advanceTimersByTimeAsync(120000)
  expect(history).toHaveBeenCalledTimes(1)
  wrapper.unmount(); expect(vi.getTimerCount()).toBe(0)
})
it('coalesces recovery after hiding during backoff', async () => {
  history.mockRejectedValueOnce(new Error('offline')).mockImplementation(async () => reply([]))
  panel(DnsRetryPanel); await vi.advanceTimersByTimeAsync(300)
  Object.defineProperty(document, 'hidden', {value: true, configurable: true}); document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(10000); expect(history).toHaveBeenCalledTimes(1)
  Object.defineProperty(document, 'hidden', {value: false, configurable: true}); document.dispatchEvent(new Event('visibilitychange'))
  await vi.advanceTimersByTimeAsync(300); expect(history).toHaveBeenCalledTimes(2)
  expect(api.post).not.toHaveBeenCalled()
})
it.each([VpnRecoveryPanel, DnsRetryPanel])('fences old reads and subscriptions when a mounted panel changes devices', async component => {
  let finish!: (value: unknown) => void
  let oldSignal: AbortSignal | undefined
  api.get.mockImplementation((url: string, options?: {signal?: AbortSignal}) => {
    if (url.endsWith('/operations')) return Promise.resolve(reply({active: [], items: [], next_cursor: ''}))
    if (url.includes('/fixture/')) {oldSignal = options?.signal; return new Promise(resolve => {finish = resolve})}
    return Promise.resolve(reply([]))
  })
  const wrapper = panel(component)
  await vi.advanceTimersByTimeAsync(300)
  await wrapper.setProps({deviceId: 'replacement'})
  expect(oldSignal?.aborted).toBe(true)
  await vi.advanceTimersByTimeAsync(300)
  finish(reply([{...request, status: 'requested'}])); await flushPromises()
  expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
  expect(api.get.mock.calls.some(([url]) => String(url).includes('/replacement/'))).toBe(true)
  wrapper.unmount(); expect(vi.getTimerCount()).toBe(0)
  expect(api.post).not.toHaveBeenCalled()
})
it('ages VPN health and Always-on evidence without polling a settled history', async () => {
  history.mockImplementation(async () => reply([]))
  const view = panel(VpnRecoveryPanel, false)
  await view.setProps({reportedAt: '2026-09-22T12:00:00Z', health: {capability_version: 2, service_present: true, tunnel_active: true, monitoring_expected: true, always_on_state: 'enabled'} as never})
  await vi.advanceTimersByTimeAsync(300)
  expect(view.text()).toContain(en.vpn_recovery.always_on_states.enabled)
  vi.setSystemTime(new Date('2000-01-01'))
  await vi.advanceTimersByTimeAsync(300001)
  expect(view.text()).toContain(en.vpn_recovery.always_on_states.not_currently_verified)
  expect(view.text()).toContain(en.vpn_recovery.states.waiting_for_device)
  expect(history).toHaveBeenCalledTimes(1); expect(operationGets()).toBe(1)
  view.unmount(); expect(vi.getTimerCount()).toBe(0)
})
