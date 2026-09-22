// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {createMemoryHistory, createRouter} from 'vue-router'
import StudentDetailView from './StudentDetailView.vue'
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

async function render() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      {path: '/students/:id', component: StudentDetailView},
      {path: '/devices/:id', component: {template: '<div />'}},
    ],
  })
  await router.push('/students/student-one?tab=activity')
  await router.isReady()
  const wrapper = mount(StudentDetailView, {
    attachTo: document.body,
    global: {
      plugins: [
        createI18n({legacy: false, locale: 'en', messages: {en}}),
        router,
      ],
      stubs: {BrowsingActivityPanel: true, IncidentSummary: true, IssueTokenDialog: true, StudentTransfer: true},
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

describe('student media activity', () => {
  it('adds a Media filter to the Activity page and renders media alongside All', async () => {
    const wrapper = await render()

    expect(button(wrapper, en.student_detail.activity.filter_all)).toBeTruthy()
    expect(button(wrapper, en.student_detail.activity.filter_web)).toBeTruthy()
    expect(button(wrapper, en.student_detail.activity.filter_media)).toBeTruthy()
    expect(wrapper.find('browsing-activity-panel-stub').exists()).toBe(true)
    expect(wrapper.text()).toContain(en.media_activity.total_label)
    expect(wrapper.text()).toContain('Usseewa')

    const request = mediaRequest()
    expect(request?.[1]).toMatchObject({
      params: {
        limit: 20,
        student_id: 'student-one',
      },
    })
    expect(request?.[1].params.since).toEqual(expect.any(String))
    expect(request?.[1].params.until).toEqual(expect.any(String))
  })

  it('switches between Web and Media categories without redesigning the page', async () => {
    const wrapper = await render()

    await button(wrapper, en.student_detail.activity.filter_media)!.trigger('click')
    await flushPromises()
    expect(wrapper.find('browsing-activity-panel-stub').exists()).toBe(false)
    expect(wrapper.text()).toContain(en.media_activity.total_label)

    await button(wrapper, en.student_detail.activity.filter_web)!.trigger('click')
    await flushPromises()
    expect(wrapper.find('browsing-activity-panel-stub').exists()).toBe(true)
    expect(wrapper.text()).not.toContain(en.media_activity.total_label)
  })

  it('applies the selected date range to media activity and DNS stats', async () => {
    const wrapper = await render()
    const initialSince = mediaRequest()?.[1].params.since
    get.mockClear()

    await button(wrapper, en.student_detail.activity.range_7d)!.trigger('click')
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()

    const statsCall = get.mock.calls.find(call => call[0] === '/teacher/dns-stats')
    expect(statsCall?.[1]).toMatchObject({params: {student_id: 'student-one', window: '7d'}})
    const mediaCall = mediaRequest()
    expect(mediaCall?.[1].params.since).not.toBe(initialSince)
  })

  it('renders overall media time and the per-app breakdown', async () => {
    const wrapper = await render()

    expect(wrapper.text()).toContain(en.media_activity.total_label)
    expect(wrapper.text()).toContain('43m')
    expect(wrapper.text()).toContain('Spotify')
    expect(wrapper.text()).toContain('Ado')
  })
})