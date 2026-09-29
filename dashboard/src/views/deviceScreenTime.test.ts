// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import DeviceDetailView from '../components/DeviceScreenTimePanel.vue'
import en from '../i18n/locales/en.json'

const api = vi.hoisted(() => ({get: vi.fn(), post: vi.fn()}))
vi.mock('../api', () => ({default: api}))
vi.mock('vue-router', () => ({useRoute: () => ({params: {id: 'device-1'}, query: {}}), useRouter: () => ({push: vi.fn()})}))
vi.mock('../stores/auth', () => ({useAuthStore: () => ({effectiveRole: 'teacher'})}))
vi.mock('../stores/ws', () => ({useWsStore: () => ({on: vi.fn(), off: vi.fn()})}))
vi.mock('../composables/useToast', () => ({useToast: () => ({add: vi.fn()})}))

const wrappers: VueWrapper[] = []
const snapshot = (entries: unknown = [
  {package_name: 'youtube', app_label: 'YouTube', foreground_ms: 80 * 60_000},
  {package_name: 'chrome', app_label: 'Chrome', foreground_ms: 20 * 60_000},
], total = 100 * 60_000) => ({
  request_id: 'snapshot-1', captured_at: new Date().toISOString(), completed_at: new Date().toISOString(),
  device_timezone: 'Europe/Istanbul', total_foreground_ms: total, entries,
})
let read: {snapshot: ReturnType<typeof snapshot> | null; pending_request: unknown; latest_result: unknown}
beforeEach(() => {
  Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  vi.useFakeTimers()
  vi.resetAllMocks()
  read = {snapshot: snapshot(), pending_request: null, latest_result: null}
  api.get.mockImplementation(async (url: string) => {
    let data: unknown = {}
    if (url === '/teacher/devices/device-1') data = {id: 'device-1', student_id: 'student-1', name: 'Tablet', platform: 'android', enrollment_status: 'enrolled', dns_status: 'active', management_status: 'online'}
    else if (url.endsWith('/operations')) data = {active: [], items: [], next_cursor: ''}
    else if (url.endsWith('/screen-time')) data = read
    else if (url.includes('/dns-stats')) data = {total: 0, blocked: 0, top_domains: []}
    else if (url.includes('/dns-logs') || url.endsWith('/user-switches')) data = {items: [], next_cursor: null}
    else if (url.includes('/students/')) data = {name: 'Ada', surname: 'Student'}
    return {data: {data, meta: {server_time: new Date().toISOString()}}}
  })
})
afterEach(() => {for (const wrapper of wrappers.splice(0)) wrapper.unmount(); vi.useRealTimers()})

async function render(history?: {window: string; since?: string; until?: string}) {
  const wrapper = mount(DeviceDetailView, {props: {deviceId: 'device-1', history}, global: {
    plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})],
    stubs: {
      RouterLink: true, IncidentSummary: true, BrowsingActivityPanel: true, UserSwitchPanel: true,
      VpnRecoveryPanel: true, IOSCompliancePanel: true, UiIcon: true, UiDialog: true, OverflowMenu: true,
    },
  }})
  wrappers.push(wrapper)
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  return wrapper
}
function screenTimeCard(wrapper: VueWrapper) {
  return wrapper.findAll('section').find(section => section.find('h2').exists() && section.find('h2').text() === 'Screen Time')!
}

describe('Activity Screen Time integration', () => {
  it('renders existing API data and retains timezone, timestamp, app details and selection clearing', async () => {
    const wrapper = await render()
    const card = screenTimeCard(wrapper)
    expect(api.get).toHaveBeenCalledWith('/teacher/devices/device-1/screen-time', {signal: expect.any(AbortSignal)})
    expect(card.get('.breakdown-readout strong').text()).toBe('1h 40m')
    expect(card.text()).toContain('Europe/Istanbul')
    expect(card.text()).toContain('Updated')
    expect(card.findAll('tbody tr')).toHaveLength(2)
    await card.get('.breakdown-legend-button').trigger('click')
    expect(card.findAll('tbody tr')).toHaveLength(1)
    expect(card.get('tbody').text()).toContain('YouTube')
    const clear = card.findAll('button').find(button => button.text().includes('Clear'))!
    await clear.trigger('click')
    expect(card.findAll('tbody tr')).toHaveLength(2)
  })

  it('keeps valid usage visible when other rows are malformed', async () => {
    read.snapshot = snapshot([null, {}, {package_name: 'youtube', foreground_ms: 60_000}], 60_000)
    const card = screenTimeCard(await render())
    expect(card.findAll('path')).toHaveLength(1)
    expect(card.get('tbody').text()).toContain('youtube')
    expect(card.get('.breakdown-readout strong').text()).toBe('1m')
  })

  it('shows zero without a pie', async () => {
    read.snapshot = snapshot([], 0)
    const card = screenTimeCard(await render())
    expect(card.find('.screen-time-pie').exists()).toBe(false)
    expect(card.text()).toContain('0m')
    expect(card.text()).toContain('No app usage was reported')
  })

  it('shows unavailable reporting without a pie', async () => {
    read.snapshot = null
    read.latest_result = {status: 'permission_denied'}
    const card = screenTimeCard(await render())
    expect(card.find('.screen-time-pie').exists()).toBe(false)
    expect(card.text()).toContain('Usage Access is denied')
    expect(card.text()).toContain('No current screen-time snapshot')
  })

  it('uses the existing loading skeleton until the first snapshot arrives', async () => {
    const original = api.get.getMockImplementation()!
    let resolve!: (value: unknown) => void
    api.get.mockImplementation((url: string) => url.endsWith('/screen-time')
      ? new Promise(done => {resolve = done}) : original(url))
    const wrapper = await render()
    expect(wrapper.find('.skeleton').exists()).toBe(true)
    expect(wrapper.find('.screen-time-pie').exists()).toBe(false)
    resolve({data: {data: read}})
    await flushPromises()
    expect(screenTimeCard(wrapper).findAll('.breakdown-slice')).toHaveLength(2)
  })

  it('preserves cached chart and status while a refresh is pending', async () => {
    read.pending_request = {id: 'pending-1', expires_at: new Date(Date.now()+60000).toISOString()}
    const card = screenTimeCard(await render())
    expect(card.attributes('aria-busy')).toBe('true')
    expect(card.text()).toContain('Refreshing')
    expect(card.findAll('.breakdown-slice')).toHaveLength(2)
  })
  it('inspects retained daily snapshots without queuing historical collection', async () => {
    const older = {...snapshot([{package_name: 'chrome', app_label: 'Chrome', foreground_ms: 60_000}], 60_000), request_id: 'older', captured_at: '2026-09-20T12:00:00Z', day_start: '2026-09-19T21:00:00Z'}
    const newer = {...snapshot(), request_id: 'newer', captured_at: '2026-09-21T12:00:00Z', day_start: '2026-09-20T21:00:00Z'}
    api.get.mockResolvedValue({data: {data: {snapshots: [older, newer]}}})
    const history = {window: '7d', since: '2026-09-19T21:00:00Z', until: '2026-09-21T21:00:00Z'}
    const wrapper = await render(history)
    expect(api.get).toHaveBeenCalledWith('/teacher/devices/device-1/screen-time', {params: history, signal: expect.any(AbortSignal)})
    expect(wrapper.get('select').element.value).toBe('newer')
    expect(wrapper.get('.breakdown-readout strong').text()).toBe('1h 40m')
    await wrapper.get('select').setValue('older')
    expect(wrapper.get('.breakdown-readout strong').text()).toBe('1m')
    expect(api.post).not.toHaveBeenCalled()
  })

})
