// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import StudentScreenTimeCard from './StudentScreenTimeCard.vue'
import en from '../i18n/locales/en.json'
import {useWsStore} from '../stores/ws'

const api = vi.hoisted(() => ({get: vi.fn(), post: vi.fn()}))
const ws = vi.hoisted(() => ({on: vi.fn(), off: vi.fn(), status: 'disconnected'}))
vi.mock('../api', () => ({default: api}))
vi.mock('../stores/ws', async () => {
  const {reactive} = await import('vue')
  const store = reactive(ws)
  return {useWsStore: () => store}
})
const wrappers: VueWrapper[] = []
const devices = [
  {id: 'android-a', student_id: 'a', platform: 'android', enrollment_status: 'enrolled'},
  {id: 'android-b', student_id: 'b', platform: 'android', enrollment_status: 'enrolled'},
  {id: 'ipad', student_id: 'c', platform: 'ios', enrollment_status: 'enrolled'},
  {id: 'removed', student_id: 'a', platform: 'android', enrollment_status: 'removed'},
]
const completed = () => ({data: {data: {snapshots: [{
  captured_at: new Date(Date.now() - 1000).toISOString(), total_foreground_ms: 3_600_000,
  entries: [{package_name: 'any.social.app', app_category: 4, foreground_ms: 3_600_000}],
}]}}})
beforeEach(() => { vi.resetAllMocks(); ws.status = 'disconnected'; vi.useFakeTimers(); vi.setSystemTime(new Date('2026-09-10T12:00:00Z')); api.get.mockResolvedValue(completed()); api.post.mockResolvedValue({data: {data: {pending: 0}}}) })
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.useRealTimers() })
async function render() {
  const wrapper = mount(StudentScreenTimeCard, {props: {devices, studentIds: ['a', 'b', 'c'], timezone: 'Europe/Istanbul'}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}})
  wrappers.push(wrapper)
  await flushPromises()
  return wrapper
}
describe('overview screen time', () => {
  it('renders cached data without waiting for the refresh request', async () => {
    api.post.mockReturnValue(new Promise(() => {}))
    const wrapper = await render()
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/teacher/overview/usage-refresh', undefined, {timeout: 15_000})
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.text()).toContain('Refreshing…')
  })
  it('preserves charts while polling and displays fresh snapshots automatically', async () => {
    api.post.mockResolvedValue({data: {data: {pending: 2}}})
    const wrapper = await render()
    let resolveRead!: (value: ReturnType<typeof completed>) => void
    const read = new Promise(resolve => { resolveRead = resolve })
    api.get.mockReturnValue(read)
    await vi.advanceTimersByTimeAsync(5_000)
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    const fresh = completed()
    fresh.data.data.snapshots[0]!.total_foreground_ms = 7_200_000
    resolveRead(fresh)
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
    api.get.mockRejectedValue(new Error('transient'))
    await vi.advanceTimersByTimeAsync(5_000)
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
    await vi.advanceTimersByTimeAsync(60_000)
    const calls = api.get.mock.calls.length
    await vi.advanceTimersByTimeAsync(60_000)
    expect(api.get).toHaveBeenCalledTimes(calls)
    expect(wrapper.text()).not.toContain('Refreshing…')
  })
  it('keeps cached reports and bounds fallback polling if the refresh response is lost', async () => {
    api.post.mockRejectedValue(new Error('timeout'))
    const wrapper = await render()
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    await vi.advanceTimersByTimeAsync(65_000)
    const calls = api.get.mock.calls.length
    expect(calls).toBeGreaterThan(2)
    expect(wrapper.text()).not.toContain('Refreshing…')
    await vi.advanceTimersByTimeAsync(10_000)
    expect(api.get).toHaveBeenCalledTimes(calls)
  })
  it('loads results missed during a websocket disconnect without requesting another push', async () => {
    const wrapper = await render()
    const fresh = completed()
    fresh.data.data.snapshots[0]!.total_foreground_ms = 7_200_000
    api.get.mockResolvedValue(fresh)
    useWsStore().status = 'connected'
    await flushPromises()
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
    expect(api.post).toHaveBeenCalledTimes(1)
  })
  it('revalidates on the existing result event and cancels polling on unmount', async () => {
    api.post.mockResolvedValue({data: {data: {pending: 2}}})
    const wrapper = await render()
    const handler = ws.on.mock.calls.find(call => call[0] === 'screen_time_result')![1]
    await handler()
    expect(api.get).toHaveBeenCalledTimes(4)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(api.get).toHaveBeenCalledTimes(4)
    expect(ws.off).toHaveBeenCalledWith('screen_time_result', handler)
  })

  function mixedCategories() {
    const response = completed()
    response.data.data.snapshots[0]!.entries = [
      {package_name: 'any.audio.app', app_category: 1, foreground_ms: 1_200_000},
      {package_name: 'any.social.app', app_category: 4, foreground_ms: 2_400_000},
    ]
    api.get.mockResolvedValue(response)
  }

  it('previews hovered sectors and legend rows, then restores the total', async () => {
    mixedCategories()
    const wrapper = await render()
    const sectors = wrapper.findAll('.screen-time-segment')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    await sectors[0]!.trigger('pointerenter')
    expect(wrapper.get('.ring-label').text()).toContain('20mAudio · 33%')
    expect(sectors[1]!.classes()).toContain('is-muted')
    expect(sectors[0]!.attributes('aria-pressed')).toBe('false')
    await sectors[0]!.trigger('pointerleave')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    await wrapper.findAll('.category-button')[1]!.trigger('pointerenter')
    expect(wrapper.get('.ring-label').text()).toContain('40mSocial · 67%')
    await wrapper.findAll('.category-button')[1]!.trigger('pointerleave')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
  })

  it('pins category selection across hover and clears it on a second click or reset', async () => {
    mixedCategories()
    const wrapper = await render()
    const sectors = wrapper.findAll('.screen-time-segment')
    await sectors[0]!.trigger('click')
    expect(sectors[0]!.attributes('aria-pressed')).toBe('true')
    expect(wrapper.findAll('.category-button')[0]!.attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('.screen-time-selection').text()).toContain('Selected: Audio')
    await sectors[1]!.trigger('pointerenter')
    expect(wrapper.get('.ring-label strong').text()).toBe('40m')
    await sectors[1]!.trigger('pointerleave')
    expect(wrapper.get('.ring-label strong').text()).toBe('20m')
    await sectors[0]!.trigger('click')
    expect(sectors[0]!.attributes('aria-pressed')).toBe('false')
    await wrapper.findAll('.category-button')[1]!.trigger('click')
    expect(sectors[1]!.attributes('aria-pressed')).toBe('true')
    await wrapper.get('.screen-time-selection button').trigger('click')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.find('.screen-time-selection button').exists()).toBe(false)
  })

  it('supports keyboard focus, Enter, Space and Escape', async () => {
    mixedCategories()
    const wrapper = await render()
    const sector = wrapper.get('.screen-time-segment')
    await sector.trigger('focus')
    expect(wrapper.get('.ring-label strong').text()).toBe('20m')
    await sector.trigger('keydown', {key: 'Enter'})
    await sector.trigger('blur')
    expect(sector.attributes('aria-pressed')).toBe('true')
    expect(sector.classes()).toContain('is-highlighted')
    await sector.trigger('keydown', {key: ' '})
    expect(sector.attributes('aria-pressed')).toBe('false')
    await sector.trigger('keydown', {key: 'Enter'})
    await sector.trigger('keydown', {key: 'Escape'})
    expect(sector.attributes('aria-pressed')).toBe('false')
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
  })

  it('clears unavailable selections after refresh and omits zero-usage categories', async () => {
    mixedCategories()
    const wrapper = await render()
    await wrapper.get('.screen-time-segment').trigger('click')
    expect(wrapper.findAll('.category-button')).toHaveLength(2)
    api.get.mockResolvedValue(completed())
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.find('.screen-time-selection button').exists()).toBe(false)
    expect(wrapper.findAll('.screen-time-segment')).toHaveLength(1)
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
  })

  it('loads enrolled Android devices and discloses reporting coverage', async () => {
    const wrapper = await render()
    expect(api.get.mock.calls.map(call => call[0])).toEqual(['/teacher/devices/android-a/screen-time', '/teacher/devices/android-b/screen-time'])
    expect(wrapper.get('.ring-label strong').text()).toBe('1h 0m')
    expect(wrapper.text()).toContain('2 of 3 students')
    expect(ws.on).toHaveBeenCalledWith('screen_time_result', expect.any(Function))
  })
  it('retains successful data on partial failure and reloads after a retry', async () => {
    api.get.mockImplementation(async (url: string) => { if (url.includes('android-b')) throw new Error('offline'); return completed() })
    const wrapper = await render()
    expect(wrapper.text()).toContain('1 of 3 students')
    expect(wrapper.text()).toContain('Some devices could not be loaded.')
    api.get.mockResolvedValue(completed())
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('2 of 3 students')
    expect(wrapper.text()).not.toContain('Some devices could not be loaded.')
  })
  it('discards cached reports if device access is revoked during refresh', async () => {
    const wrapper = await render()
    api.get.mockRejectedValue({isAxiosError: true, response: {status: 403}})
    await wrapper.get('.screen-time-footer button').trigger('click')
    await flushPromises()
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
  })
  it('shows an empty state when the period has no completed reports', async () => {
    const response = completed()
    response.data.data.snapshots = []
    api.get.mockResolvedValue(response)
    const wrapper = await render()
    expect(wrapper.find('.screen-time-ring').exists()).toBe(false)
    expect(wrapper.text()).toContain('No screen-time reports for this period.')
  })
  it('reloads and recalculates daily averages for 7 and 30 days', async () => {
    const wrapper = await render()
    const response = completed()
    response.data.data.snapshots.push({...response.data.data.snapshots[0]!, captured_at: '2026-09-09T12:00:00Z', total_foreground_ms: 10_800_000, entries: []})
    api.get.mockResolvedValue(response)
    await wrapper.setProps({window: '7d'})
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith('/teacher/devices/android-b/screen-time', {params: {window: '7d'}, timeout: 10_000})
    expect(wrapper.get('.today-badge').text()).toBe('7 Days')
    expect(wrapper.get('.ring-label strong').text()).toBe('2h 0m')
    await wrapper.setProps({window: '30d'})
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith('/teacher/devices/android-b/screen-time', {params: {window: '30d'}, timeout: 10_000})
    expect(wrapper.get('.today-badge').text()).toBe('30 Days')
    expect(wrapper.get('.ring-label').text()).not.toContain('Today')
  })

  it('shows a retryable error when all reads fail', async () => {
    api.get.mockRejectedValue(new Error('unavailable'))
    const wrapper = await render()
    expect(wrapper.text()).toContain('Screen time could not be loaded. Try again.')
    expect(wrapper.get('.screen-time-footer button').attributes('disabled')).toBeUndefined()
  })
})
