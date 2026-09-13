// @vitest-environment jsdom
import {expect, it} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import OperationsTimers from './OperationsTimers.vue'
import type {OperationsHost} from '../operations'
const host: OperationsHost = {id: 'host', name: 'Production', role: 'production', online: true, active: true, last_seen: 1000, revision: '1', capabilities: ['repair_timer'], observation: {executor_version: '1', observed_at: 1000, disk: {total: 100, free: 50, used: 50}, timers: [{name: 'vidi-backup.timer', available: true, ready: true, repairable: true, revision: 'a'.repeat(64), service_state: 'failed'}]}}
function render(locale = 'en') { return mount(OperationsTimers, {props: {host, enabled: true, now: 1000}, global: {plugins: [createI18n({legacy: false, locale, messages: {en: {}, tr: {}}})]}}) }
it('reviews the observed timer revision without claiming that a failed job recovered', async () => {
  const wrapper = render()
  expect(wrapper.text()).toContain('Schedule enabled and verified')
  expect(wrapper.text()).toContain('The last job failed')
  await wrapper.get('button').trigger('click')
  expect(wrapper.emitted('repair')?.[0]).toEqual([{timer: 'vidi-backup.timer', timer_revision: 'a'.repeat(64)}])
  wrapper.unmount()
})
it('disables repair on stale, future, offline and unauthorized observations', async () => {
  const wrapper = render()
  for (const props of [{now: 1121}, {now: 999}, {now: 1000, host: {...host, online: false}}, {host, enabled: false}]) {
    await wrapper.setProps(props)
    expect(wrapper.get('button').attributes('disabled')).toBeDefined()
  }
  expect(wrapper.emitted('repair')).toBeUndefined()
  wrapper.unmount()
})
it('does not offer another host role or repair without a reviewed configuration', async () => {
  const wrapper = render('tr')
  expect(wrapper.text()).toContain('Yedek zamanlamaları')
  await wrapper.setProps({host: {...host, role: 'verifier'}})
  expect(wrapper.findAll('article')).toHaveLength(0)
  await wrapper.setProps({host: {...host, observation: {...host.observation, timers: [{name: 'vidi-backup.timer', available: false}]}}})
  expect(wrapper.text()).toContain('Zamanlama durumu bilinmiyor')
  expect(wrapper.get('button').attributes('disabled')).toBeDefined()
  wrapper.unmount()
})
