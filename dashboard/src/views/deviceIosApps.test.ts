// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import DeviceDetailView from './DeviceDetailView.vue'
import en from '../i18n/locales/en.json'
import {newRecoveryHint, submissionStorageKey, writeRecoveryHint} from '../composables/operationRecoveryHints'

const api = vi.hoisted(() => ({get: vi.fn(), post: vi.fn()}))
const toast = vi.hoisted(() => ({add: vi.fn()}))
vi.mock('../api', () => ({default: api}))
vi.mock('vue-router', () => ({useRoute: () => ({params: {id: 'device-1', section: 'apps'}, query: {}}), useRouter: () => ({push: vi.fn()})}))
vi.mock('../stores/auth', () => ({useAuthStore: () => ({effectiveRole: 'teacher'})}))
vi.mock('../stores/ws', () => ({useWsStore: () => ({on: vi.fn(), off: vi.fn()})}))
vi.mock('../composables/useToast', () => ({useToast: () => toast}))

interface IOSAppRow { bundle_id: string; name: string; version: string | null; captured_at: string }

const CACHED_APPS: IOSAppRow[] = [
  {bundle_id: 'com.vidi.old', name: 'Old Cached App', version: '1.0', captured_at: '2026-09-19T12:00:00Z'},
]

const DEVICE_URL = '/teacher/devices/device-1'
const APPS_URL = '/teacher/devices/device-1/ios/apps'
const REFRESH_URL = '/teacher/devices/device-1/ios/apps/refresh'
const OPERATIONS_URL = '/teacher/devices/device-1/operations'
const OP_ID = 'op_00000000000000000000000000000001'
let operation: any = null
let inventoryRevision = 'inv_cached'
const SCREEN_TIME_URL = '/teacher/devices/device-1/screen-time?summary=true'

let device: any
let installedApps: IOSAppRow[]
let screenTime: any
let wrappers: VueWrapper[] = []

const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value))

function baseDevice(platform: string): any {
  return {
    id: 'device-1', student_id: 'student-1', udid: 'udid-1', platform,
    name: 'Tablet', model: 'Model', os_version: '17.0',
    last_checkin: null, last_management_checkin: null, last_dns_at: null,
    last_private_relay_attempt_at: null, last_ip: null, last_asn: null, last_ip_type: null,
    enrollment_status: 'enrolled', management_status: 'online', dns_status: 'active',
    vpn_suspected: false, enrolled_at: '2026-01-01T00:00:00Z',
    locked_until: null, lock_revision: 0,
    protection_health: null, protection_health_reported_at: null, integrity: null,
  }
}

function iosDevice(timestamp: string | null = '2026-09-19T12:00:00Z', appsState = 'success'): any {
  return {
    ...baseDevice('ios'),
    ios: {
      mdm_state: 'enrolled', last_mdm_contact: null, profiles: [],
      inventory_timestamp: null, inventory_state: 'not_requested',
      profiles_state: 'not_requested', apps_state: appsState,
      installed_apps_timestamp: timestamp,
      dns_state: 'not_requested', management_removed: false,
    },
  }
}

function androidDevice(): any {
  return baseDevice('android')
}

function markFreshSnapshot(timestamp: string, apps: IOSAppRow[] = []): void {
  device.ios.installed_apps_timestamp = timestamp
  device.ios.apps_state = 'success'
  installedApps = apps
  inventoryRevision = 'inv_completed'
  operation = {...operation, version: 2, terminal: true, state: 'verified', evidence: 'committed_snapshot', result_code: 'snapshot_committed', snapshot: {revision: inventoryRevision, captured_at: timestamp}}
}

const operationStatusGets = () => api.get.mock.calls.filter(([url]) => url === OPERATIONS_URL).length
const iosAppsGets = () => api.get.mock.calls.filter(([url]) => url === APPS_URL).length
const screenTimeGets = () => api.get.mock.calls.filter(([url]) => url === SCREEN_TIME_URL).length
const refreshPosts = () => api.post.mock.calls.filter(([url]) => url === REFRESH_URL).length

async function settle(ms = 0): Promise<void> {
  await vi.advanceTimersByTimeAsync(ms)
}

beforeEach(() => {
  sessionStorage.clear()
  localStorage.setItem('token', `fixture.${btoa(JSON.stringify({sub: '11111111-1111-4111-8111-111111111111', ver: 0}))}.fixture`)
  Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  vi.useFakeTimers()
  vi.resetAllMocks()
  operation = null; inventoryRevision = 'inv_cached'
  device = iosDevice()
  installedApps = clone(CACHED_APPS)
  screenTime = {pending_request: null, snapshot: null, latest_result: null}
  api.get.mockImplementation(async (url: string) => {
    let data: unknown
    if (url === DEVICE_URL) data = clone(device)
    else if (url === OPERATIONS_URL) data = {active: operation && !operation.terminal ? [clone(operation)] : [], items: operation ? [clone(operation)] : [], next_cursor: ''}
    else if (url === APPS_URL) return {data: {data: clone(installedApps), meta: {captured_at: device.ios.installed_apps_timestamp, revision: inventoryRevision}}}
    else if (url === SCREEN_TIME_URL) data = clone(screenTime)
    else if (url.includes('/dns-stats')) data = {total: 0, blocked: 0, top_domains: []}
    else if (url.includes('/dns-logs') || url.endsWith('/user-switches')) data = {items: [], next_cursor: null}
    else if (url.includes('/students/')) data = {name: 'Ada', surname: 'Student'}
    else data = {}
    return {data: {data, meta: {server_time: new Date().toISOString()}}}
  })
  api.post.mockImplementation(async () => {
    operation ??= {protocol_version: 1, operation_id: OP_ID, kind: 'ios_inventory', device_id: 'device-1', version: 1, state: 'waiting_for_device', terminal: false, evidence: 'none', accepted_at: new Date().toISOString(), updated_at: new Date().toISOString(), expires_at: null}
    return {data: {data: {delivery: 'pending_reconciliation'}, meta: {operation: {operation_id: OP_ID}, server_time: new Date().toISOString()}}}
  })
})

afterEach(() => {
  for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  vi.useRealTimers()
})

async function render(): Promise<VueWrapper> {
  const wrapper = mount(DeviceDetailView, {global: {
    plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})],
    stubs: {
      RouterLink: true, IncidentSummary: true, BrowsingActivityPanel: true, UserSwitchPanel: true,
      VpnRecoveryPanel: true, IOSCompliancePanel: true, IOSProfileIntegrityPanel: true,
      IOSRelayPanel: true, DnsRetryPanel: true, DeviceDeveloper: true, UiIcon: true, UiDialog: true,
      OverflowMenu: true,
    },
  }})
  wrappers.push(wrapper)
  await settle(600)
  return wrapper
}

function dispose(wrapper: VueWrapper): void {
  const index = wrappers.indexOf(wrapper)
  if (index >= 0) wrappers.splice(index, 1)
  wrapper.unmount()
}

const APPS_REFRESH_BUTTON_TEXTS = ['Refresh Installed Apps', 'Refreshing…', 'Working…']

function appsRefreshButton(wrapper: VueWrapper) {
  return wrapper.findAll('button').find(button => APPS_REFRESH_BUTTON_TEXTS.includes(button.text()))!
}

function appsRefreshDisabled(wrapper: VueWrapper): boolean {
  return (appsRefreshButton(wrapper).element as HTMLButtonElement).disabled
}

describe('iOS device detail installed-app inventory lifecycle', () => {
  it('shows cached apps, queues exactly one refresh and keeps waiting on the same timestamp', async () => {
    const wrapper = await render()

    expect(iosAppsGets()).toBe(1)
    expect(refreshPosts()).toBe(1)
    expect(api.get.mock.calls.filter(([url]) => url === DEVICE_URL)).toHaveLength(1)
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).toContain('Refreshing…')
    expect(wrapper.text()).toContain('Showing last known inventory while the device refreshes.')
    expect(appsRefreshDisabled(wrapper)).toBe(true)

    const deviceGetsAfterOpen = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterOpen + 1)
    expect(iosAppsGets()).toBe(1)
    expect(wrapper.text()).toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(true)

    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterOpen + 2)
    expect(iosAppsGets()).toBe(1)
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).toContain('Refreshing…')
  })

  it('does not queue an iOS inventory refresh for Android devices', async () => {
    device = androidDevice()
    const wrapper = await render()

    expect(refreshPosts()).toBe(0)
    expect(iosAppsGets()).toBe(0)
    expect(api.get).toHaveBeenCalledWith(SCREEN_TIME_URL, {signal: expect.any(AbortSignal)})
    expect(wrapper.text()).toContain('Apps')
  })

  it('downloads a committed revision once and stops fast status polling', async () => {
    const wrapper = await render()
    expect(wrapper.text()).toContain('Old Cached App')

    markFreshSnapshot('2026-09-19T12:01:00Z', [
      {bundle_id: 'com.vidi.new', name: 'New Fresh App', version: '2.0', captured_at: '2026-09-19T12:01:00Z'},
    ])
    await settle(5300)

    expect(iosAppsGets()).toBe(2)
    expect(wrapper.text()).toContain('New Fresh App')
    expect(wrapper.findAll('[role="status"]').some(status => status.text().includes('Result verified'))).toBe(true)
    expect(wrapper.text()).not.toContain('Old Cached App')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(wrapper.text()).not.toContain('Showing last known inventory while the device refreshes.')
    expect(wrapper.text()).toContain('Received')
    expect(appsRefreshDisabled(wrapper)).toBe(false)

    const deviceGetsAfterSwap = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterSwap)
  })

  it('recognizes the first snapshot when there is no baseline timestamp', async () => {
    device = iosDevice(null, 'not_requested')
    const wrapper = await render()
    expect(refreshPosts()).toBe(1)
    expect(wrapper.text()).toContain('Refreshing…')

    markFreshSnapshot('2026-09-19T19:30:15Z', [
      {bundle_id: 'com.vidi.first', name: 'First Inventory', version: '1.0', captured_at: '2026-09-19T19:30:15Z'},
    ])
    await settle(5300)

    expect(iosAppsGets()).toBe(2)
    expect(wrapper.text()).toContain('First Inventory')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(false)
  })

  it('waits for the first inventory instead of claiming an empty successful result', async () => {
    device = iosDevice(null, 'not_requested')
    installedApps = []
    const wrapper = await render()

    expect(wrapper.text()).toContain('Refreshing…')
    expect(wrapper.text()).not.toContain('The device reported an empty visible-app list.')
    expect(wrapper.text()).not.toContain('No app inventory has been requested yet.')
    expect(wrapper.text()).not.toContain('Showing last known inventory while the device refreshes.')
    expect(appsRefreshDisabled(wrapper)).toBe(true)

    markFreshSnapshot('2026-09-19T19:30:15Z')
    await settle(5300)

    expect(wrapper.text()).toContain('The device reported an empty visible-app list.')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(false)
  })

  it('treats a fresh empty inventory as a successful result', async () => {
    device = iosDevice('2026-09-19T12:00:00Z', 'not_requested')
    const wrapper = await render()
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).toContain('Showing last known inventory while the device refreshes.')

    markFreshSnapshot('2026-09-19T12:01:00Z')
    await settle(5300)

    expect(iosAppsGets()).toBe(2)
    expect(wrapper.text()).not.toContain('Old Cached App')
    expect(wrapper.text()).toContain('The device reported an empty visible-app list.')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(wrapper.text()).not.toContain('Showing last known inventory while the device refreshes.')
    expect(appsRefreshDisabled(wrapper)).toBe(false)

    const deviceGetsAfterSwap = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterSwap)
  })

  it('retains cached inventory and retries a failed committed-revision download without another scan', async () => {
    const wrapper = await render()
    const original = api.get.getMockImplementation()!
    api.get.mockImplementation((url: string) => url === APPS_URL
      ? Promise.reject(new Error('offline'))
      : original(url))

    markFreshSnapshot('2026-09-19T12:01:00Z')
    await settle(5300)

    expect(iosAppsGets()).toBe(2)
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(false)
    expect(wrapper.text()).toContain('Failed to load installed apps.')
    expect(refreshPosts()).toBe(1)

    const deviceGetsAfterSwap = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterSwap)
  })

  it('shows the local refreshing state while the server keeps reporting apps_state success', async () => {
    const wrapper = await render()
    expect(device.ios.apps_state).toBe('success')
    expect(wrapper.text()).toContain('Old Cached App')

    await settle(5300)
    expect(device.ios.apps_state).toBe('success')

    expect(wrapper.text()).toContain('Refreshing…')
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).toContain('Showing last known inventory while the device refreshes.')
    expect(appsRefreshDisabled(wrapper)).toBe(true)
  })

  it('preserves the cached list when the refresh POST fails and leaves no polling behind', async () => {
    api.post.mockImplementation(async (url: string) => {
      if (url === REFRESH_URL) throw new Error('offline')
      return {data: {data: {}}}
    })
    const wrapper = await render()

    expect(refreshPosts()).toBe(1)
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(wrapper.text()).not.toContain('Showing last known inventory while the device refreshes.')
    expect(appsRefreshDisabled(wrapper)).toBe(false)
    expect(toast.add).not.toHaveBeenCalled()

    const deviceGetsAfterOpen = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterOpen)
  })

  it('ends the manual refresh state with the existing error toast when the POST fails', async () => {
    api.post.mockImplementation(async (url: string) => {
      if (url === REFRESH_URL) throw new Error('offline')
      return {data: {data: {}}}
    })
    const wrapper = await render()
    expect(appsRefreshDisabled(wrapper)).toBe(false)

    await appsRefreshButton(wrapper).trigger('click')
    await settle()

    expect(refreshPosts()).toBe(2)
    expect(toast.add).toHaveBeenCalledWith('Failed to run the iOS action.')
    expect(toast.add).not.toHaveBeenCalledWith('App inventory refresh queued.', 'info')
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(false)
  })

  it('keeps cached apps and retries on schedule when one status poll fails', async () => {
    const wrapper = await render()
    const original = api.get.getMockImplementation()!
    api.get.mockImplementation((url: string) => url === OPERATIONS_URL
      ? Promise.reject(new Error('offline'))
      : original(url))

    const deviceGetsAfterOpen = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterOpen + 1)
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(true)

    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterOpen + 2)
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).toContain('Refreshing…')
    expect(refreshPosts()).toBe(1)
  })

  it('stops polling after the 60 second window without touching cached apps or the command', async () => {
    const wrapper = await render()
    const deviceGetsAfterOpen = operationStatusGets()

    await settle(60000)
    const checks = operationStatusGets() - deviceGetsAfterOpen
    expect(checks).toBeGreaterThan(0)
    expect(checks).toBeLessThanOrEqual(20)

    const deviceGetsAtTimeout = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAtTimeout)
    expect(iosAppsGets()).toBe(1)
    expect(refreshPosts()).toBe(1)
    expect(wrapper.text()).toContain('Old Cached App')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(wrapper.text()).not.toContain('Showing last known inventory while the device refreshes.')
    expect(wrapper.text()).toContain('Received')
    expect(appsRefreshDisabled(wrapper)).toBe(false)
  })

  it('uses the same lifecycle for the manual Refresh Installed Apps action', async () => {
    const wrapper = await render()
    expect(refreshPosts()).toBe(1)
    expect(appsRefreshDisabled(wrapper)).toBe(true)

    await settle(60000)
    expect(appsRefreshDisabled(wrapper)).toBe(false)

    await appsRefreshButton(wrapper).trigger('click')
    await settle()

    expect(refreshPosts()).toBe(2)
    expect(toast.add).toHaveBeenCalledWith('App inventory refresh queued.', 'info')
    expect(wrapper.text()).toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(true)

    await settle(300)
    const deviceGetsAfterClick = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterClick + 1)
    expect(wrapper.text()).toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(true)

    markFreshSnapshot('2026-09-19T13:00:00Z', [
      {bundle_id: 'com.vidi.manual', name: 'Manual Refresh App', version: '3.0', captured_at: '2026-09-19T13:00:00Z'},
    ])
    await settle(5300)

    expect(iosAppsGets()).toBe(2)
    expect(wrapper.text()).toContain('Manual Refresh App')
    expect(wrapper.text()).not.toContain('Refreshing…')
    expect(appsRefreshDisabled(wrapper)).toBe(false)

    const deviceGetsAfterSwap = operationStatusGets()
    await settle(5300)
    expect(operationStatusGets()).toBe(deviceGetsAfterSwap)
  })

  it('ignores a delayed status response that resolves after unmount', async () => {
    const wrapper = await render()
    let resolvePoll: ((value: unknown) => void) | null = null
    const original = api.get.getMockImplementation()!
    api.get.mockImplementation((url: string) => url === OPERATIONS_URL
      ? new Promise(resolve => { resolvePoll = resolve })
      : original(url))

    await settle(5300)
    expect(resolvePoll).not.toBeNull()

    dispose(wrapper)
    device.ios.installed_apps_timestamp = '2026-09-19T19:30:15Z'
    resolvePoll!({data: {data: {active: [], items: [], next_cursor: ''}, meta: {server_time: new Date().toISOString()}}})
    await settle()

    expect(iosAppsGets()).toBe(1)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('observes Android work through compact operations and clears timers on unmount', async () => {
    device = androidDevice()
    screenTime = {pending_request: {id: 'request-1', status: 'pending', expires_at: '2026-09-19T13:00:00Z', requested_at: '2026-09-19T12:00:00Z'}, snapshot: null, latest_result: null}
    const wrapper = await render()

    expect(screenTimeGets()).toBe(1)
    await settle(5300)
    expect(screenTimeGets()).toBe(1) // pending status does not repeatedly download the snapshot

    dispose(wrapper)
    const readsAtUnmount = screenTimeGets()
    await settle(30000)
    expect(screenTimeGets()).toBe(readsAtUnmount)
    expect(vi.getTimerCount()).toBe(0)
  })
})

it('reload resolves an ambiguous inventory acceptance without another POST', async () => {
  writeRecoveryHint(submissionStorageKey('device-1', 'ios_inventory'), newRecoveryHint('11111111-1111-4111-8111-111111111111'))
  operation = {protocol_version: 1, operation_id: OP_ID, kind: 'ios_inventory', device_id: 'device-1', version: 1, state: 'waiting_for_device', terminal: false, evidence: 'none', accepted_at: new Date().toISOString(), updated_at: new Date().toISOString(), expires_at: null}
  const original = api.get.getMockImplementation()!
  api.get.mockImplementation((url: string, options?: any) => url === '/teacher/operations/lookup'
    ? Promise.resolve({data: {data: {confirmed: true, operation: clone(operation)}, meta: {server_time: new Date().toISOString()}}}) : original(url, options))
  const wrapper = await render()
  expect(refreshPosts()).toBe(0)
  markFreshSnapshot('2026-09-22T12:00:00Z', [])
  await settle(5500)
  expect(wrapper.text()).not.toContain('Old Cached App')
  expect(iosAppsGets()).toBe(2)
})

it('a missing receipt after reload remains unconfirmed and never silently resubmits', async () => {
  writeRecoveryHint(submissionStorageKey('device-1', 'ios_inventory'), newRecoveryHint('11111111-1111-4111-8111-111111111111'))
  const original = api.get.getMockImplementation()!
  api.get.mockImplementation((url: string, options?: any) => url === '/teacher/operations/lookup'
    ? Promise.resolve({data: {data: {confirmed: false}}}) : original(url, options))
  const wrapper = await render()
  await settle(65000)
  expect(refreshPosts()).toBe(0)
  expect(wrapper.text()).toContain('Old Cached App')
  expect(wrapper.text()).toContain(en.device_operations.observation_ended)
})
