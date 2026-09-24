// @vitest-environment jsdom
// Copied unchanged into the detached baseline checkout for before/after runs.
import {afterAll, afterEach, expect, it, vi} from 'vitest'
import {defineComponent, h, onUpdated} from 'vue'
import {mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {writeFileSync} from 'node:fs'
import HomeView from './HomeView.vue'
import DeviceDetailView from './DeviceDetailView.vue'
import en from '../i18n/locales/en.json'
const fixture = vi.hoisted(() => ({get: vi.fn(), post: vi.fn(), listeners: new Map<string, Set<(data?: any) => void>>(), ws: null as any}))
vi.mock('../api', () => ({default: {get: fixture.get, post: fixture.post}}))
vi.mock('../stores/auth', () => ({useAuthStore: () => ({effectiveRole: 'teacher', user: {id: 'teacher-fixture'}})}))
vi.mock('vue-router', () => ({useRoute: () => ({params: {id: 'device-0', section: 'apps'}, query: {}}), useRouter: () => ({push: vi.fn()})}))
vi.mock('../stores/ws', async () => {
  const {reactive} = await import('vue')
  fixture.ws = reactive({status: 'connected', pendingCount: 0,
    on(topic: string, callback: (data?: any) => void) {if (!fixture.listeners.has(topic)) fixture.listeners.set(topic, new Set()); fixture.listeners.get(topic)!.add(callback)},
    off(topic: string, callback: (data?: any) => void) {fixture.listeners.get(topic)?.delete(callback)},
  })
  return {useWsStore: () => fixture.ws}
})
vi.mock('../composables/useToast', () => ({useToast: () => ({add: vi.fn()})}))
const reports: any[] = []
let wrappers: VueWrapper[] = []
afterEach(() => {wrappers.splice(0).forEach(w => w.unmount()); vi.useRealTimers()})
afterAll(() => {if (process.env.VIDI_HTTP_MEASUREMENTS) writeFileSync(process.env.VIDI_HTTP_MEASUREMENTS, JSON.stringify(reports, null, 2) + '\n')})
const operationID = 'op_00000000000000000000000000000001'
function emit(topic: string, value?: unknown) {for (const callback of fixture.listeners.get(topic) ?? []) callback(value)}
function visibility(hidden: boolean) {Object.defineProperty(document, 'hidden', {value: hidden, configurable: true}); document.dispatchEvent(new Event('visibilitychange'))}
for (const count of [10, 100, 500]) it(`measures actual mounted reads and rendering with ${count} devices`, async () => {
  vi.useFakeTimers(); vi.setSystemTime(new Date('2026-09-22T12:00:00Z')); visibility(false); fixture.listeners.clear(); sessionStorage.clear()
  let phase = 'mount', chartUpdates = 0, completion = false, accepted = false
  const requests: Array<{phase: string; method: string; url: string; bytes: number}> = []
  const devices = Array.from({length: count}, (_, i) => ({id: `device-${i}`, student_id: `student-${i}`, platform: 'ios', enrollment_status: 'enrolled', management_status: 'online', name: `Tablet ${i}`, model: 'iPad', enrolled_at: '2026-01-01T00:00:00Z', last_checkin: null, last_dns_at: null, locked_until: null, protection_health: null, ios: {mdm_state: 'enrolled', profiles: [], inventory_timestamp: null, profiles_state: 'not_requested', inventory_state: 'not_requested', installed_apps_timestamp: '2026-09-21T12:00:00Z', apps_state: 'success'}}))
  const students = devices.map(d => ({id: d.student_id, name: 'Fixture', surname: d.student_id}))
  const operation = () => ({protocol_version: 1, operation_id: operationID, kind: 'ios_inventory', device_id: 'device-0', version: completion ? 2 : 1, state: completion ? 'verified' : 'waiting_for_device', terminal: completion, evidence: completion ? 'committed_snapshot' : 'none', accepted_at: '2026-09-22T12:00:00Z', updated_at: new Date().toISOString(), expires_at: null, ...(completion ? {snapshot: {revision: 'inv_completed', captured_at: '2026-09-22T12:00:30Z'}} : {})})
  function response(method: string, url: string, data: unknown, extra: Record<string, unknown> = {}) {
    const body = {data, meta: {server_time: new Date().toISOString(), ...extra}}
    requests.push({phase, method, url, bytes: new TextEncoder().encode(JSON.stringify(body)).length})
    return {data: body}
  }
  fixture.get.mockImplementation(async (url: string) => {
    if (url === '/teacher/devices') return response('GET', url, devices)
    if (url === '/teacher/students') return response('GET', url, students)
    if (url === '/teacher/devices/device-0') return response('GET', url, {...devices[0], ios: {...devices[0]!.ios, installed_apps_timestamp: completion ? '2026-09-22T12:00:30Z' : '2026-09-21T12:00:00Z'}})
    if (url.includes('/incidents/counts')) return response('GET', url, {teacher: 0, dev: 0})
    if (url.includes('/dns-logs')) return response('GET', url, {items: [], next_cursor: null})
    if (url.includes('/dns-stats')) return response('GET', url, {total: 0, blocked: 0, top_domains: [], chart: {window: 'today', timezone: 'UTC', range_start: '2026-09-22T00:00:00Z', range_end: '2026-09-23T00:00:00Z', generated_at: new Date().toISOString(), through_log_id: -1, granularity: 'hour', activity: [{start: '2026-09-22T12:00:00Z', total: 0, allowed: 0, blocked: 0}], breakdown: []}})
    if (url.endsWith('/ios/apps')) return response('GET', url, completion ? [] : [{bundle_id: 'cached.example', name: 'Cached Fixture', version: '1'}], {revision: completion ? 'inv_completed' : 'inv_cached', captured_at: completion ? '2026-09-22T12:00:30Z' : '2026-09-21T12:00:00Z'})
    if (url.endsWith('/operations')) return response('GET', url, {active: accepted && !completion ? [operation()] : [], items: accepted ? [operation()] : [], next_cursor: ''})
    if (url.includes('/students/')) return response('GET', url, students[0])
    return response('GET', url, [])
  })
  fixture.post.mockImplementation(async (url: string) => {if (url.endsWith('/ios/apps/refresh')) accepted = true; return response('POST', url, {}, {operation: {operation_id: operationID}})})
  const Chart = defineComponent({props: ['activity'], setup(props) {onUpdated(() => chartUpdates++); return () => h('div', JSON.stringify(props.activity))}})
  const global = {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})], stubs: {RouterLink: {template: '<a><slot/></a>'}, StudentScreenTimeCard: true, IncidentSummary: true, DnsActivityArea: Chart, UiIcon: true, DomainIcon: true, BrowsingActivityPanel: true, UserSwitchPanel: true, VpnRecoveryPanel: true, DnsRetryPanel: true, IOSCompliancePanel: true, IOSProfileIntegrityPanel: true, IOSRelayPanel: true, DeviceDeveloper: true, UiDialog: true, OverflowMenu: true}}
  const summarize = (view: string, phaseName: string) => {
    const rows = requests.filter(r => r.phase === phaseName)
    reports.push({devices: count, view, phase: phaseName, gets: rows.filter(r => r.method === 'GET').length, posts: rows.filter(r => r.method === 'POST').length, response_bytes: rows.reduce((n,r) => n+r.bytes,0), whole_device_gets: rows.filter(r => r.url === '/teacher/devices/device-0').length, chart_updates: chartUpdates, endpoints: Object.fromEntries([...new Set(rows.map(r => `${r.method} ${r.url}`))].map(key => [key, rows.filter(r => `${r.method} ${r.url}` === key).length]))})
  }
  wrappers = [mount(HomeView, {global}), mount(HomeView, {global})]
  await vi.advanceTimersByTimeAsync(1200); summarize('two_home_consumers', phase)
  phase = 'event_burst'; chartUpdates = 0
  for (let i = 1; i <= count; i++) {emit('dns_log', {id: i, device_id: `device-${(i-1)%count}`, domain: 'fixture.example', queried_at: new Date().toISOString(), blocked: false}); emit('dns_statistics'); await vi.advanceTimersByTimeAsync(10)}
  await vi.advanceTimersByTimeAsync(1000); summarize('two_home_consumers', phase)
  if (process.env.VIDI_MEASUREMENT_BASELINE !== '1') {
    const snapshots = requests.filter(r => r.phase === phase && r.url === '/teacher/dns-stats').length
    expect(chartUpdates).toBeLessThanOrEqual(2 * (Math.ceil((count * 10 + 1000) / 500) + snapshots))
  }
  phase = 'hidden'; chartUpdates = 0; visibility(true); await vi.advanceTimersByTimeAsync(60000); summarize('two_home_consumers', phase)
  if (process.env.VIDI_MEASUREMENT_BASELINE !== '1') expect(requests.filter(r => r.phase === 'hidden')).toHaveLength(0)
  phase = 'reconnect_visible'; visibility(false); fixture.ws.status = 'disconnected'; await vi.advanceTimersByTimeAsync(1); fixture.ws.status = 'connected'; emit('reconcile'); await vi.advanceTimersByTimeAsync(1200); summarize('two_home_consumers', phase)
  wrappers.splice(0).forEach(w => w.unmount())
  reports.push({devices: count, view: 'two_home_consumers', phase: 'disposed', timers: vi.getTimerCount(), listeners: [...fixture.listeners.values()].reduce((n,s) => n+s.size,0)})
  requests.length = 0; fixture.listeners.clear(); phase = 'mount'; chartUpdates = 0
  wrappers = [mount(DeviceDetailView, {global})]; await vi.advanceTimersByTimeAsync(1200); summarize('one_device_inventory', phase)
  phase = 'pending'; await vi.advanceTimersByTimeAsync(15000); summarize('one_device_inventory', phase)
  phase = 'hidden'; visibility(true); await vi.advanceTimersByTimeAsync(10000); summarize('one_device_inventory', phase)
  phase = 'completed_download'; completion = true; visibility(false); emit('operation_updated', {device_id: 'device-0', operation_id: operationID, version: 2}); emit('reconcile'); await vi.advanceTimersByTimeAsync(6500); summarize('one_device_inventory', phase)
  wrappers.splice(0).forEach(w => w.unmount())
  reports.push({devices: count, view: 'one_device_inventory', phase: 'disposed', timers: vi.getTimerCount(), listeners: [...fixture.listeners.values()].reduce((n,s) => n+s.size,0)})
  expect(requests.filter(r => r.method === 'POST' && r.url.endsWith('/ios/apps/refresh'))).toHaveLength(1)
  if (process.env.VIDI_MEASUREMENT_BASELINE !== '1') {
    expect(requests.filter(r => r.phase === 'hidden' && r.method === 'GET')).toHaveLength(0)
    expect(requests.filter(r => r.phase === 'pending' && r.url === '/teacher/devices/device-0')).toHaveLength(0)
    expect(vi.getTimerCount()).toBe(0)
  }
})
