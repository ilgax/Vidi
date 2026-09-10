// @vitest-environment jsdom
import {afterEach, describe, expect, it} from 'vitest'
import {mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import ScreenTimePie from './ScreenTimePie.vue'
import {buildScreenTimeChartItems, screenTimeDurationParts} from './screenTimeChartMath'
import en from '../../i18n/locales/en.json'

const wrappers: VueWrapper[] = []
const entries = [
  {package_name: 'youtube', app_label: 'YouTube', foreground_ms: 80 * 60_000},
  {package_name: 'chrome', app_label: 'Chrome', foreground_ms: 45 * 60_000},
  {package_name: 'discord', app_label: 'Discord', foreground_ms: 30 * 60_000},
  {package_name: 'other', app_label: 'Other', foreground_ms: 15 * 60_000},
]
const i18n = createI18n({legacy: false, locale: 'en', messages: {en}})
function formatDuration(value: number) {
  const {hours, minutes, lessThanMinute} = screenTimeDurationParts(value)
  const prefix = 'device_detail.screen_time.'
  if (lessThanMinute) return i18n.global.t(prefix + 'duration_less_than_minute')
  return i18n.global.t(prefix + (hours ? 'duration_hours' : 'duration_minutes'), {hours, minutes})
}
function render(data: unknown = entries, total: unknown = 170 * 60_000) {
  const wrapper = mount(ScreenTimePie, {props: {
    items: buildScreenTimeChartItems(data, total, 'Other'), selectedId: null, formatDuration,
    labels: {title: 'Usage by app', total: 'Screen time', description: 'App usage shares', empty: 'No app usage'},
  }})
  wrappers.push(wrapper)
  return wrapper
}
afterEach(() => { for (const wrapper of wrappers.splice(0)) wrapper.unmount() })

describe('Screen Time pie', () => {
  it('renders snapshot proportions with human durations, total and accessible tooltips', () => {
    const wrapper = render()
    expect(wrapper.findAll('path')).toHaveLength(4)
    expect(wrapper.get('.breakdown-readout').text()).toBe('2h 50mScreen time')
    const legend = wrapper.findAll('.breakdown-legend-button')
    expect(legend.map(button => button.attributes('aria-label'))).toEqual([
      'YouTube: 1h 20m (47%)', 'Chrome: 45m (26%)', 'Discord: 30m (18%)', 'Other: 15m (9%)',
    ])
    expect(wrapper.get('path title').text()).toBe(legend[0]!.attributes('aria-label'))
    expect(wrapper.get('path').attributes('d')).not.toMatch(/NaN|Infinity/)
  })

  it.each([[134, '2h 14m'], [48, '48m'], [6, '6m'], [0.5, '<1m']])('formats %s minutes as %s', (minutes, expected) => {
    const duration = Number(minutes) * 60_000
    const wrapper = render([{package_name: 'app', foreground_ms: duration}], duration)
    expect(wrapper.get('.breakdown-readout strong').text()).toBe(expected)
    expect(wrapper.get('path').attributes('d')!.match(/A100 100/g)).toHaveLength(2)
    expect(wrapper.get('.breakdown-legend-values').text()).toContain('100%')
  })

  it('previews on hover/focus and supports keyboard, legend and persisted selection', async () => {
    const wrapper = render()
    const slices = wrapper.findAll('path')
    await slices[0]!.trigger('pointerenter')
    expect(wrapper.get('.breakdown-readout').text()).toContain('YouTube · 47%')
    expect(slices[1]!.classes()).toContain('is-muted')
    expect(wrapper.emitted('select')).toBeUndefined()
    await slices[0]!.trigger('pointerleave')
    expect(wrapper.get('.breakdown-readout').text()).toContain('2h 50m')
    await slices[1]!.trigger('focus')
    await slices[1]!.trigger('keydown', {key: 'Enter'})
    await slices[1]!.trigger('keydown', {key: ' '})
    expect(wrapper.emitted('select')).toEqual([['app:chrome'], ['app:chrome']])
    await wrapper.setProps({selectedId: 'app:chrome'})
    await slices[1]!.trigger('blur')
    expect(slices[1]!.attributes('aria-pressed')).toBe('true')
    await wrapper.findAll('.breakdown-legend-button')[0]!.trigger('click')
    expect(wrapper.emitted('select')?.[2]).toEqual(['app:youtube'])
  })

  it('keeps grouped legend, SVG tooltip and selection in agreement and exposes full long names', async () => {
    const name = 'A very long application name '.repeat(8)
    const wrapper = render([
      {package_name: 'long', app_label: name, foreground_ms: 98 * 60_000},
      {package_name: 'small', foreground_ms: 2 * 60_000},
    ], 100 * 60_000)
    expect(wrapper.get('.breakdown-legend-name span').attributes('title')).toBe(name.trim())
    const other = wrapper.findAll('.breakdown-legend-button')[1]!
    expect(other.attributes('title')).toBe('Other: 2m (2%)')
    expect(wrapper.findAll('path')[1]!.attributes('aria-label')).toBe(other.attributes('aria-label'))
    await other.trigger('click')
    expect(wrapper.emitted('select')?.[0]).toEqual(['other_apps'])
  })

  it.each([[], null, undefined, [null, {}, {package_name: 'bad', foreground_ms: -1}]])('shows no fake pie for missing/malformed usage %s', data => {
    const wrapper = render(data, 0)
    expect(wrapper.find('svg').exists()).toBe(false)
    expect(wrapper.get('[role=status]').text()).toBe('No app usage')
  })
})
