// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createI18n } from 'vue-i18n'
import DeviceDetailView from './DeviceDetailView.vue'
import ActivityView from './ActivityView.vue'
import TeacherProtectionPanel from '../components/TeacherProtectionPanel.vue'
import {
  activityLocation,
  legacyDeviceLocation,
  protectionCheckLocation,
} from '../activityNavigation'
import en from '../i18n/locales/en.json'
import type { Device } from '../teacherDevice'
const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({ effectiveRole: 'teacher', impersonateUser: null }),
}))
vi.mock('../stores/ws', () => ({
  useWsStore: () => ({ on: vi.fn(), off: vi.fn() }),
}))
vi.mock('../composables/useToast', () => ({
  useToast: () => ({ add: vi.fn() }),
}))
const device = {
  id: 'device-one',
  student_id: 'student-one',
  name: 'Tablet',
  platform: 'android',
  model: 'Galaxy Tab',
  os_version: '16',
  enrollment_status: 'enrolled',
  management_status: 'online',
} as Device
const events = Array.from({ length: 5 }, (_, i) => ({
  key: String(i),
  title: `Activity ${i}`,
  type: ['media', 'network', 'blocked'][i % 3],
  timestamp: '2026-09-22T12:00:00Z',
  device_id: device.id,
  student_id: device.student_id,
  target: ['media', 'network', 'blocks'][i % 3],
  uploaded: 0,
  downloaded: 0,
}))
const wrappers: VueWrapper[] = []
const i18n = () => createI18n({ legacy: false, locale: 'en', messages: { en } })
beforeEach(() => {
  vi.clearAllMocks()
  api.get.mockImplementation(async (url: string) => ({
    data: {
      data:
        url === '/teacher/devices'
          ? [device]
          : url === '/teacher/students'
            ? [{ id: device.student_id, name: 'Ada' }]
            : url === '/teacher/student-groups'
              ? []
              : url.endsWith('/protection')
                ? {
                    classification: 'healthy',
                    checks: [{ name: 'network', state: 'active' }],
                    can_retry: true,
                  }
                : url.endsWith('/apps-summary')
                  ? { count: 74, refreshed_at: '2026-09-22T12:00:00Z' }
                  : url.includes('/activity')
                    ? { items: events, next_cursor: 'page-two' }
                    : url.includes('/students/')
                      ? { name: 'Ada', surname: 'Student' }
                      : url.includes('/screen-time')
                        ? {
                            snapshot: {
                              completed_at: new Date().toISOString(),
                            },
                            pending_request: null,
                          }
                        : device,
    },
  }))
})
afterEach(() => wrappers.splice(0).forEach((w) => w.unmount()))
async function render(path = '/devices/device-one') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/devices/:id/:section?', component: DeviceDetailView },
      { path: '/activity/:section', component: ActivityView },
      { path: '/students/:id?', component: { template: '<div />' } },
    ],
  })
  await router.push(path)
  await router.isReady()
  const wrapper = mount(RouterView, {
    global: {
      plugins: [router, i18n()],
      stubs: {
        AppBlockingPanel: true,
        DeviceRemoteManagement: true,
        IncidentSummary: true,
        DeviceUserSwitchActivity: true,
        StudentScreenTimeCard: true,
        MediaActivityPanel: true,
        BrowsingActivityPanel: true,
        ActivityNetworkSummary: true,
      },
    },
  })
  wrappers.push(wrapper)
  await flushPromises()
  return { wrapper, router }
}
describe('teacher Device Details and Activity boundary', () => {
  it('renders four durable tabs and a bounded preview without historical panels', async () => {
    const { wrapper } = await render()
    expect(wrapper.findAll('[role=tab]').map((x) => x.text())).toEqual([
      'Overview',
      'Apps',
      'Protection',
      'Settings',
    ])
    for (const event of events) expect(wrapper.text()).toContain(event.title)
    expect(wrapper.text()).toContain('74')
    expect(wrapper.text()).toContain('Ada Student')
    expect(
      api.get.mock.calls.some(([url]) =>
        /media-activities|dns-logs|\/ios\/apps$|\/relay(?:$|\/activity)|network-activity|\/app-blocking/.test(
          url,
        ),
      ),
    ).toBe(false)
    expect(wrapper.text()).not.toContain('Diagnostics')
    expect(wrapper.find('table').exists()).toBe(false)
  })
  it('opens full Activity with the device in the URL and server query', async () => {
    const { wrapper, router } = await render()
    const link = wrapper
      .findAll('a')
      .find((x) => x.text().includes(en.activity.view_all))!
    expect(link.attributes('href')).toBe(
      '/activity/overview?device_id=device-one',
    )
    await link.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.device_id).toBe(device.id)
    expect(api.get).toHaveBeenCalledWith(
      '/teacher/activity',
      expect.objectContaining({
        params: expect.objectContaining({ device_id: device.id, limit: 50 }),
      }),
    )
  })
  it('restores deep linked tabs and filters in a fresh view', async () => {
    const { wrapper } = await render('/devices/device-one/settings')
    expect(wrapper.get('[aria-selected=true]').text()).toBe('Settings')
    expect(wrapper.find('app-blocking-panel-stub').exists()).toBe(true)
    const activity = await render(
      '/activity/blocks?device_id=device-one&from=2026-09-01&to=2026-09-21',
    )
    expect(activity.wrapper.get('[aria-selected=true]').text()).toBe('Blocks')
    expect(api.get).toHaveBeenCalledWith(
      '/teacher/activity',
      expect.objectContaining({
        params: expect.objectContaining({
          kind: 'blocks',
          device_id: device.id,
          since: new Date('2026-09-01T00:00:00').toISOString(),
        }),
      }),
    )
  })
  it('pages on the server and does not accumulate history in the browser', async () => {
    const { wrapper } = await render('/activity/overview?device_id=device-one')
    await wrapper
      .findAll('button')
      .find((x) => x.text() === en.activity.next)!
      .trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(
      '/teacher/activity',
      expect.objectContaining({
        params: expect.objectContaining({ before: 'page-two', limit: 50 }),
      }),
    )
    expect(
      wrapper.findAll('a').filter((x) => x.text() === 'Activity 0'),
    ).toHaveLength(1)
  })
  it('retains legacy locations as scoped Activity or device-state routes', () => {
    expect(legacyDeviceLocation('device-one', '#media')).toEqual(
      activityLocation('media', 'device-one'),
    )
    expect(legacyDeviceLocation('device-one', '#dns-logs')).toEqual(
      activityLocation('network', 'device-one'),
    )
    expect(legacyDeviceLocation('device-one', '#vpn-recovery')).toBe(
      '/devices/device-one/protection',
    )
  })
})
describe('protection check navigation', () => {
  it('opens the page that manages or observes each check', () => {
    expect(protectionCheckLocation('management', 'device-one')).toBe(
      '/devices/device-one/settings',
    )
    expect(protectionCheckLocation('restrictions', 'device-one')).toBe(
      '/devices/device-one/apps',
    )
    expect(protectionCheckLocation('dns', 'device-one')).toEqual(
      activityLocation('network', 'device-one'),
    )
    expect(protectionCheckLocation('network', 'device-one')).toEqual(
      activityLocation('network', 'device-one'),
    )
  })
})
describe('teacher protection language and recovery actions', () => {
  it.each(['healthy', 'device', 'vidi', 'offline'] as const)(
    'renders %s without internal reasons and gates remediation',
    async (classification) => {
      const wrapper = mount(TeacherProtectionPanel, {
        props: {
          device,
          status: {
            classification,
            state: 'active',
            checks: [{ name: 'network', state: 'active' }],
            can_retry: true,
            can_relaunch: true,
            can_retry_dns: false,
            can_repair_profile: true,
          },
        },
        global: {
          plugins: [i18n()],
          stubs: {
            RouterLink: true,
            VpnRecoveryPanel: true,
            DnsRetryPanel: true,
          },
        },
      })
      wrappers.push(wrapper)
      expect(wrapper.text()).toContain(
        en.device_ia.classifications[classification],
      )
      if (classification !== 'healthy')
        expect(wrapper.text()).toContain(
          en.device_ia.explanations[classification],
        )
      expect(wrapper.text()).not.toMatch(
        /Student issue|relay_health_timeout|certificate|CONNECT/,
      )
      expect(wrapper.find('vpn-recovery-panel-stub').exists()).toBe(
        classification === 'device',
      )
      expect(
        wrapper.findAll('button').some((b) => b.text() === en.device_ia.repair),
      ).toBe(classification === 'device')
      await wrapper
        .findAll('button')
        .find((b) => b.text() === en.device_ia.retry)!
        .trigger('click')
      expect(wrapper.emitted('retry')).toHaveLength(1)
    },
  )
})
