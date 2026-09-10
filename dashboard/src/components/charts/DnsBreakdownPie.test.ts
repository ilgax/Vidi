// @vitest-environment jsdom
import {afterEach, describe, expect, it} from 'vitest'
import {mount, type VueWrapper} from '@vue/test-utils'
import DnsBreakdownPie from './DnsBreakdownPie.vue'
import type {DnsBreakdownItem} from './types'

const wrappers: VueWrapper[] = []
function render(breakdown: DnsBreakdownItem[] = [{kind: 'category', category_id: 'social', count: 60}, {kind: 'manual', count: 40}]) {
  const wrapper = mount(DnsBreakdownPie, {attachTo: document.body, props: {
    breakdown, activeSegment: null,
    labels: {title: 'Blocked by category', description: 'Blocked queries counted once', total: 'Blocked', empty: 'No blocked queries'},
    labelForSegment: item => item.category_id ?? item.kind,
    formatTooltip: (item, total) => `${item.category_id ?? item.kind}: ${item.count} (${Math.round(item.count / total * 100)}%)`,
  }})
  wrappers.push(wrapper)
  return wrapper
}
afterEach(() => { for (const wrapper of wrappers.splice(0)) wrapper.unmount() })

describe('interactive block breakdown', () => {
  it('previews hovered slices without changing the filter and restores the total on leave', async () => {
    const wrapper = render()
    const slices = wrapper.findAll('path')
    expect(wrapper.get('.breakdown-readout').text()).toContain('100')
    await slices[0]!.trigger('pointerenter')
    expect(slices[0]!.classes()).toContain('is-highlighted')
    expect(slices[1]!.classes()).toContain('is-muted')
    expect(wrapper.get('.breakdown-readout').text()).toContain('social · 60%')
    expect(wrapper.emitted('select-segment')).toBeUndefined()
    await slices[0]!.trigger('pointerleave')
    expect(wrapper.get('.breakdown-readout').text()).toContain('100')
    expect(slices[1]!.classes()).not.toContain('is-muted')
  })

  it('supports keyboard and legend selection with the original filter payloads', async () => {
    const wrapper = render()
    const slice = wrapper.get('path')
    await slice.trigger('focus')
    expect(slice.classes()).toContain('is-highlighted')
    await slice.trigger('keydown', {key: 'Enter'})
    expect(wrapper.emitted('select-segment')?.[0]).toEqual([{kind: 'category', category_id: 'social'}])
    await wrapper.setProps({activeSegment: {kind: 'category', category_id: 'social'}})
    expect(slice.attributes('aria-pressed')).toBe('true')
    await slice.trigger('blur')
    expect(slice.classes()).toContain('is-highlighted')
    await wrapper.findAll('.breakdown-legend-button')[1]!.trigger('click')
    expect(wrapper.emitted('select-segment')?.[1]).toEqual([{kind: 'manual'}])
    await slice.trigger('keydown', {key: ' '})
    expect(wrapper.emitted('select-segment')?.[2]).toEqual([{kind: 'category', category_id: 'social'}])
  })

  it('announces an empty state without invisible or invalid slices', () => {
    const wrapper = render([{kind: 'manual', count: 0}])
    expect(wrapper.find('svg').exists()).toBe(false)
    expect(wrapper.get('[role=status]').text()).toBe('No blocked queries')
  })

  it('retains selection on every row matching the original category filter', async () => {
    const wrapper = render([{kind: 'manual', count: 60}, {kind: 'manual', count: 40}])
    await wrapper.setProps({activeSegment: {kind: 'manual'}})
    expect(wrapper.findAll('path').map(slice => slice.attributes('aria-pressed'))).toEqual(['true', 'true'])
    expect(wrapper.findAll('.is-selected')).toHaveLength(2)
  })
})
