// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {createMemoryHistory, createRouter} from 'vue-router'
import ActivityView from './ActivityView.vue'
import en from '../i18n/locales/en.json'

const {get, ws} = vi.hoisted(() => ({
  get: vi.fn(),
  ws: {status: 'disconnected', on: vi.fn(), off: vi.fn(), pendingCount: 0},
}))
vi.mock('../api', () => ({
  default: {get, post: vi.fn(), put: vi.fn(), delete: vi.fn()},
}))
vi.mock('../stores/ws', () => ({useWsStore: () => ws}))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({effectiveRole: 'teacher', impersonateUser: null, user: {id: 'teacher', role: 'teacher'}}),
}))

const wrappers: VueWrapper[] = []

const student = {id: 'student-one', name: 'Ada', surname: 'Yılmaz', is_active: true}
const device = {
  id: 'device-one',
  student_id: student.id,
  platform: 'android',
  name: 'Galaxy Tab S9',
  enrollment_status: 'enrolled',
  management_status: 'online',
  dns_status: 'active',
  blocked_count: 0,
}

function mediaPage() {
  return {
    items: [
      {
        id: 'media-1',
        client_activity_id: 'client-1',
        device_id: 'device-one',
        package_name: 'com.spotify.music',
        app_name: 'Spotify',
        title: 'Usseewa',
        creator: 'Ado',
        subtitle: null,
        media_duration_ms: 200_000,
        first_started_at: '2026-09-20T20:04:00Z',
        last_ended_at: '2026-09-20T20:08:12Z',
        observed_playing_ms: 252_000,
        playing_ms: 252_000,
      },
    ],
    next_cursor: null,
    summary: {
      total_playing_ms: 2_580_000,
      apps: [{package_name: 'com.spotify.music', app_name: 'Spotify', playing_ms: 2_580_000}],
    },
  }
}

const ipad = {...device, id: 'device-ipad', platform: 'ios', name: 'iPad Air'}

async function render(path = '/activity/media?student_id=student-one&window=today') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      {path: '/activity/:section', component: ActivityView},
      {path: '/devices/:id', component: {template: '<div />'}},
    ],
  })
  await router.push(path)
  await router.isReady()
  const wrapper = mount(ActivityView, {
    attachTo: document.body,
    global: {
      plugins: [
        createI18n({legacy: false, locale: 'en', messages: {en}}),
        router,
      ],
      stubs: {ActivityNetworkSummary: true, BrowsingActivityPanel: true, IncidentSummary: true, IssueTokenDialog: true, StudentTransfer: true},
    },
  })
  wrappers.push(wrapper)
  await flushPromises()
  return wrapper
}

function button(wrapper: VueWrapper, text: string) {
  return wrapper.findAll('button').find(node => node.text() === text)
}

function mediaRequest() {
  return get.mock.calls.filter(call => call[0] === '/teacher/media-activities').at(-1)
}

beforeEach(() => {
  vi.useFakeTimers(); Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  vi.clearAllMocks()
  get.mockImplementation(async (url: string) => {
    let data: unknown = []
    if (url === '/teacher/students/student-one') data = student
    if (url === '/teacher/devices') data = [device]
    if (url === '/teacher/students') data = [student]
    if (url === '/teacher/activity') data = {items: [], next_cursor: null}
    if (url === '/teacher/schedules') data = []
    if (url === '/teacher/dns-stats') data = {total: 0, blocked: 0}
    if (url === '/teacher/dns-logs') data = {items: []}
    if (url === '/teacher/media-activities') data = mediaPage()
    return {data: {data}}
  })
})

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('global Activity media with a student scope', () => {
  it('renders the existing media intervals and server summary', async () => {
    const wrapper = await render()
    expect(wrapper.text()).toContain('Usseewa')
    expect(wrapper.text()).toContain('Ado')
    expect(wrapper.text()).toContain('43m')
    expect(wrapper.text()).toContain('Spotify')
    expect(mediaRequest()?.[1]).toMatchObject({params: {limit: 20, student_id: 'student-one', since: expect.any(String), until: expect.any(String)}})
  })
  it('switches between Network and Media using durable routes', async () => {
    const wrapper = await render()
    await button(wrapper, en.activity.sections.network)!.trigger('click')
    await flushPromises()
    expect(wrapper.find('browsing-activity-panel-stub').exists()).toBe(true)
    expect(wrapper.text()).not.toContain(en.media_activity.total_label)
    await button(wrapper, en.activity.sections.media)!.trigger('click')
    await flushPromises()
    expect(wrapper.find('browsing-activity-panel-stub').exists()).toBe(false)
    expect(wrapper.text()).toContain('Usseewa')
    expect(mediaRequest()?.[1].params.student_id).toBe('student-one')
  })
  it('applies the selected date range to the existing media query', async () => {
    const wrapper = await render()
    const initialSince = mediaRequest()?.[1].params.since
    await button(wrapper, en.activity.ranges['7d'])!.trigger('click')
    await flushPromises()
    expect(mediaRequest()?.[1].params.since).not.toBe(initialSince)
    expect(mediaRequest()?.[1].params.student_id).toBe('student-one')
  })
  it('passes a custom date range through the URL-backed filter', async () => {
    const wrapper = await render()
    await wrapper.findAll('input[type=date]')[0]!.setValue('2026-09-01')
    await flushPromises()
    expect(mediaRequest()?.[1].params.since).toBe(new Date('2026-09-01T00:00:00').toISOString())
  })
  it('offers only Android devices on the Media and Screen time tabs', async () => {
    get.mockImplementation(async (url: string) => ({data: {data:
      url === '/teacher/devices' ? [device, ipad] :
      url === '/teacher/students' ? [student] :
      url === '/teacher/activity' ? {items: [], next_cursor: null} :
      url === '/teacher/media-activities' ? mediaPage() : []}}))
    const wrapper = await render('/activity/media?student_id=student-one&device_id=device-ipad&window=today')
    const options = () => wrapper.findAll('select')[2]!.findAll('option').map(option => option.text())
    expect(options()).toEqual([en.activity.all_devices, 'Galaxy Tab S9'])
    expect((wrapper.findAll('select')[2]!.element as HTMLSelectElement).value).toBe('')
    expect(mediaRequest()?.[1].params.device_id).toBeUndefined()
    await button(wrapper, en.activity.sections['screen-time'])!.trigger('click')
    await flushPromises()
    expect(options()).toEqual([en.activity.all_devices, 'Galaxy Tab S9'])
    await button(wrapper, en.activity.sections.network)!.trigger('click')
    await flushPromises()
    expect(options()).toEqual([en.activity.all_devices, 'Galaxy Tab S9', 'iPad Air'])
    expect((wrapper.findAll('select')[2]!.element as HTMLSelectElement).value).toBe('device-ipad')
  })
})
