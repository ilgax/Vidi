// @vitest-environment jsdom
import {afterEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import OperationsResources from './OperationsResources.vue'
import {operationsApi as api, type OperationsHost} from '../operations'

vi.mock('../operations', () => ({operationsApi: {get: vi.fn()}}))
const host: OperationsHost = {
  id: 'host', name: 'Production', role: 'production', online: true, active: true, last_seen: 1000, revision: '1', capabilities: [],
  observation: {observed_at: 999, executor_version: '1', disk: {total: 100, free: 10, used: 90},
    memory: {MemTotal: 100, MemAvailable: 50, SwapTotal: 0, SwapFree: 0},
    cpu: {cores: 2, interval_seconds: 20, busy_percent: 40, iowait_percent: 5, steal_percent: 0}},
}
const wrappers: ReturnType<typeof mount>[] = []
function render(value = host, locale = 'en') {
  const wrapper = mount(OperationsResources, {props: {host: value, now: 1000}, global: {plugins: [createI18n({legacy: false, locale, messages: {en: {}, tr: {}}})]}})
  wrappers.push(wrapper)
  return wrapper
}
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.resetAllMocks() })

describe('operations resources', () => {
  it('shows current values and explains absent swap without a fake zero measurement', async () => {
    vi.mocked(api.get).mockResolvedValue({data: {samples: []}})
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('40.0%')
    expect(wrapper.text()).toContain('90.0%')
    expect(wrapper.text()).toContain('No swap configured')
    expect(wrapper.find('select').attributes('aria-label')).toBe('Metric')
    expect(wrapper.text()).toContain('No measurements for this metric')
    expect(wrapper.find('svg').exists()).toBe(false)
  })
  it('withholds current readings when offline or dated in the future', async () => {
    vi.mocked(api.get).mockResolvedValue({data: {samples: []}})
    const wrapper = render({...host, online: false})
    await flushPromises()
    expect(wrapper.text()).not.toContain('40.0%')
    expect(wrapper.text()).toContain('Live resource measurements are unavailable')
    await wrapper.setProps({host: {...host, observation: {...host.observation, observed_at: 1001}}})
    expect(wrapper.text()).not.toContain('40.0%')
  })
  it('discards delayed responses after switching the history period', async () => {
    let resolveFirst!: (value: unknown) => void
    vi.mocked(api.get).mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }) as ReturnType<typeof api.get>)
    vi.mocked(api.get).mockResolvedValueOnce({data: {samples: []}})
    const wrapper = render()
    await wrapper.findAll('button').find(button => button.text() === '30 days')!.trigger('click')
    await flushPromises()
    resolveFirst({data: {samples: [{at: 990, observed_at: 990, cpu: {busy_percent: 99}}]}})
    await flushPromises()
    expect(wrapper.find('svg').exists()).toBe(false)
    expect(wrapper.text()).toContain('Hourly peaks')
    expect(vi.mocked(api.get).mock.calls[1]![1]!.params).toEqual({hourly: true})
  })
  it('provides Turkish labels and an accessible table for observed history', async () => {
    vi.mocked(api.get).mockResolvedValue({data: {samples: [{at: 990, observed_at: 990, cpu: {busy_percent: 35}}]}})
    const wrapper = render(host, 'tr')
    await flushPromises()
    expect(wrapper.text()).toContain('Sunucu kaynakları')
    expect(wrapper.find('svg').attributes('aria-label')).toContain('CPU kullanımı')
    expect(wrapper.find('table').text()).toContain('35.0%')
  })
})
