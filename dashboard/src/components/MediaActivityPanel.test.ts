// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import MediaActivityPanel from './MediaActivityPanel.vue'
import en from '../i18n/locales/en.json'
import {formatDeviceTime} from '../deviceDetailFormatting'

const api = vi.hoisted(() => ({get: vi.fn()}))
vi.mock('../api', () => ({default: api}))

const wrappers: VueWrapper[] = []

function mediaPage(overrides: Record<string, unknown> = {}) {
  return {
    items: [
      {
        id: 'activity-1',
        client_activity_id: 'client-1',
        device_id: 'device-1',
        package_name: 'com.spotify.music',
        app_name: 'Spotify',
        title: 'Usseewa',
        creator: 'Ado',
        subtitle: 'Kyougen',
        media_duration_ms: 200_000,
        first_started_at: '2026-09-20T20:04:00Z',
        last_ended_at: '2026-09-20T20:08:12Z',
        observed_playing_ms: 252_000,
        playing_ms: 252_000,
      },
      {
        id: 'activity-2',
        client_activity_id: 'client-2',
        device_id: 'device-1',
        package_name: 'com.example.unknown',
        app_name: '',
        title: null,
        creator: null,
        subtitle: null,
        media_duration_ms: null,
        first_started_at: '2026-09-20T19:00:00Z',
        last_ended_at: '2026-09-20T19:00:20Z',
        observed_playing_ms: 20_000,
        playing_ms: 20_000,
      },
    ],
    next_cursor: null,
    summary: {
      total_playing_ms: 2_700_000,
      apps: [
        {package_name: 'com.spotify.music', app_name: 'Spotify', playing_ms: 2_580_000},
        {package_name: 'com.google.android.youtube', app_name: 'YouTube', playing_ms: 120_000},
      ],
    },
    ...overrides,
  }
}

function render(props: Record<string, unknown> = {}) {
  const wrapper = mount(MediaActivityPanel, {
    props: {
      studentId: 'student-1',
      deviceIds: ['device-1'],
      since: '2026-09-20T00:00:00Z',
      until: '2026-09-20T23:59:59Z',
      ...props,
    },
    global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})], stubs: {RouterLink: {props: ['to'], template: '<a :href="to"><slot /></a>'}}},
  })
  wrappers.push(wrapper)
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.get.mockResolvedValue({data: {data: mediaPage()}})
})

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
})

describe('media activity panel', () => {
  it('requests the selected student and range with pagination', async () => {
    const wrapper = render()
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith('/teacher/media-activities', {
      params: {
        limit: 20,
        student_id: 'student-1',
        since: '2026-09-20T00:00:00Z',
        until: '2026-09-20T23:59:59Z',
      },
    })
    expect(wrapper.text()).toContain('Media')
  })

  it('renders the total, per-app breakdown and interval-derived durations', async () => {
    const wrapper = render()
    await flushPromises()

    expect(wrapper.text()).toContain(en.media_activity.total_label)
    expect(wrapper.text()).toContain('45m')
    expect(wrapper.text()).toContain('Spotify')
    expect(wrapper.text()).toContain('43m')
    expect(wrapper.text()).toContain('YouTube')
    expect(wrapper.text()).toContain('2m')
    expect(wrapper.text()).toContain('Usseewa')
    expect(wrapper.text()).toContain('Ado · Kyougen')
    expect(wrapper.text()).toContain(en.media_activity.played.replace('{duration}', '4m 12s'))
  })

  it('falls back to Media playback and package for missing metadata', async () => {
    const wrapper = render()
    await flushPromises()

    expect(wrapper.text()).toContain(en.media_activity.untitled)
    expect(wrapper.text()).toContain('com.example.unknown')
    // The entry without creator/subtitle must not render an empty secondary line.
    const secondaryLines = wrapper.findAll('.media-entry p').filter(node => node.text() === '')
    expect(secondaryLines).toHaveLength(0)
    expect(wrapper.text()).not.toContain('null')
  })

  it('shows the observed time range without deriving duration from boundaries', async () => {
    const wrapper = render()
    await flushPromises()

    const expected = `${formatDeviceTime('2026-09-20T20:04:00Z')}–${formatDeviceTime('2026-09-20T20:08:12Z')}`
    expect(wrapper.text()).toContain(expected)
  })

  it('pauses at eight rows until View all is selected', async () => {
    api.get.mockResolvedValue({
      data: {
        data: mediaPage({
          items: Array.from({length: 10}, (_, index) => ({
            ...mediaPage().items[0],
            id: `activity-${index}`,
            client_activity_id: `client-${index}`,
            title: `Track ${index}`,
          })),
          next_cursor: 'next',
        }),
      },
    })
    const wrapper = render()
    await flushPromises()

    expect(wrapper.findAll('.media-entry')).toHaveLength(8)
    const viewAll = wrapper.findAll('button').find(node => node.text() === en.media_activity.view_all)!
    await viewAll.trigger('click')
    expect(wrapper.findAll('.media-entry')).toHaveLength(10)
  })

  it('reloads when the selected range changes', async () => {
    const wrapper = render()
    await flushPromises()
    api.get.mockClear()

    await wrapper.setProps({since: '2026-09-14T00:00:00Z'})
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith(
      '/teacher/media-activities',
      expect.objectContaining({
        params: expect.objectContaining({since: '2026-09-14T00:00:00Z'}),
      }),
    )
  })

  it('renders an error state with retry instead of stale data', async () => {
    api.get.mockRejectedValue(new Error('offline'))
    const wrapper = render()
    await flushPromises()

    expect(wrapper.text()).toContain(en.media_activity.error)
    const retry = wrapper.findAll('button').find(node => node.text() === en.media_activity.retry)!
    api.get.mockResolvedValue({data: {data: mediaPage()}})
    await retry.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Usseewa')
  })
})

it.each(['student', 'global'])('renders artwork and summary icons in %s Activity', async scope => {
  const artwork = 'a'.repeat(64)
  const icon = 'b'.repeat(64)
  const page = mediaPage()
  api.get.mockImplementation((path: string) => Promise.resolve(path === '/teacher/media-activities'
    ? {data: {data: {...page, items: [{...page.items[0], artwork_sha256: artwork, app_icon_sha256: icon}],
      summary: {total_playing_ms: 252000, apps: [{package_name: 'spotify', app_name: 'Spotify', playing_ms: 252000, icon_device_id: 'device-1', app_icon_sha256: icon}]}}}}
    : {status: 200, data: new Blob(['image'], {type: 'image/png'})}))
  URL.createObjectURL = vi.fn().mockReturnValueOnce('blob:app-icon').mockReturnValueOnce('blob:artwork')
  URL.revokeObjectURL = vi.fn()
  const wrapper = render(scope === 'global' ? {globalScope: true, studentId: undefined, deviceIds: [], groupId: 'group-1', deviceNames: {'device-1': 'Ada’s tablet'}} : {})
  await flushPromises()
  expect(wrapper.findAll('img')).toHaveLength(2)
  expect(wrapper.findAll('img')[0]!.classes()).toContain('object-contain')
  expect(wrapper.findAll('img')[1]!.classes()).toContain('object-cover')
  expect(api.get).toHaveBeenCalledWith(`/teacher/media-assets/device-1/${icon}`, expect.objectContaining({responseType: 'blob'}))
  expect(wrapper.text()).toContain('4m 12s')
  expect(api.get).toHaveBeenCalledWith(`/teacher/media-assets/device-1/${artwork}`, expect.objectContaining({responseType: 'blob'}))
  if (scope === 'global') {
    expect(wrapper.get('a[href="/devices/device-1"]').text()).toBe('Ada’s tablet')
    expect(api.get).toHaveBeenCalledWith('/teacher/media-activities', expect.objectContaining({params: expect.objectContaining({group_id: 'group-1'})}))
  }
})
