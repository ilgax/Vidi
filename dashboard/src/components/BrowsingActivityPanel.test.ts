// @vitest-environment jsdom
import {afterEach, beforeEach, expect, it, vi} from 'vitest'
import {mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import Panel from './BrowsingActivityPanel.vue'
import en from '../i18n/locales/en.json'
const mocks = vi.hoisted(() => ({get: vi.fn(), on: vi.fn(), off: vi.fn()}))
vi.mock('../api', () => ({default: {get: mocks.get}}))
vi.mock('../stores/auth', () => ({useAuthStore: () => ({effectiveRole: 'teacher'})}))
vi.mock('../stores/ws', () => ({useWsStore: () => ({on: mocks.on, off: mocks.off})}))
let wrapper: VueWrapper | undefined
const row = (id: number) => ({id, device_id: 'dvc_a', classification: 'browsing', site: `site${id}.test`, confidence: 90, foreground_package: 'com.android.chrome', started_at: '2026-09-22T12:00:00Z', last_observed_at: '2026-09-22T12:01:00Z', dns_query_count: 1})
function visible(value: boolean) { Object.defineProperty(document, 'hidden', {value: !value, configurable: true}); document.dispatchEvent(new Event('visibilitychange')) }
beforeEach(() => { vi.useFakeTimers(); vi.resetAllMocks(); visible(true) })
afterEach(() => { wrapper?.unmount(); wrapper = undefined; expect(vi.getTimerCount()).toBe(0); vi.useRealTimers() })
function render(props = {deviceId: 'dvc_a'}) {
  wrapper = mount(Panel, {props, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}})
  return wrapper
}
it('subscribes only to its device and repairs hidden history without a socket reconnect', async () => {
  mocks.get.mockResolvedValueOnce({data: {data: {items: [row(1)], next_cursor: 'oldest'}}}).mockResolvedValue({data: {data: {items: [row(2), row(1)], next_cursor: 'newest'}}})
  const view = render()
  expect(mocks.on).toHaveBeenCalledWith('browsing_activity', expect.any(Function), {device: 'dvc_a'})
  await vi.advanceTimersByTimeAsync(300)
  visible(false); await vi.advanceTimersByTimeAsync(60000)
  expect(mocks.get).toHaveBeenCalledTimes(1)
  visible(true)
  const reconcile = mocks.on.mock.calls.find(([topic]) => topic === 'reconcile')![1]
  reconcile(); reconcile(); await vi.advanceTimersByTimeAsync(300)
  expect(mocks.get).toHaveBeenCalledTimes(2)
  expect(view.text()).toContain('site2.test')
  expect(view.findAll('li')).toHaveLength(2)
  await view.findAll('button').find(button => button.text() === 'View all')!.trigger('click')
  await view.findAll('button').find(button => button.text() === 'Load more')!.trigger('click')
  expect(mocks.get.mock.calls.at(-1)![1].params.before).toBe('oldest')
})
it('does not broaden a missing scope and fences a late response on resource change', async () => {
  let finish!: (value: unknown) => void
  mocks.get.mockReturnValueOnce(new Promise(resolve => {finish = resolve})).mockResolvedValue({data: {data: {items: [], next_cursor: null}}})
  const view = render({deviceId: ''})
  await vi.advanceTimersByTimeAsync(300)
  expect(mocks.on.mock.calls.filter(([topic]) => topic === 'browsing_activity')).toHaveLength(0)
  expect(mocks.get).not.toHaveBeenCalled()
  await view.setProps({deviceId: 'dvc_a'}); await vi.advanceTimersByTimeAsync(300)
  await view.setProps({deviceId: 'dvc_b'})
  finish({data: {data: {items: [row(1)], next_cursor: null}}})
  await vi.advanceTimersByTimeAsync(300)
  expect(view.text()).not.toContain('site1.test')
  expect(mocks.on).toHaveBeenLastCalledWith('browsing_activity', expect.any(Function), {device: 'dvc_b'})
})
