// @vitest-environment jsdom
import {describe, expect, it} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import SecurityUpdates from './SecurityUpdates.vue'
import type {Operation, SecurityUpdateSnapshot} from '../operations'

const data: SecurityUpdateSnapshot = {format: 1, available: true, observed_at: 1000, distribution: 'Ubuntu 24.04', count: 0, held_count: 0, packages: [], fingerprint: 'a'.repeat(64), reboot_required: false, index_freshness: 'fresh', index_refreshed_at: 990}
const operation: Operation = {id: 'op', host: 'host', action: 'security_updates', status: 'succeeded', created: 990, arguments: {}, result: {data}}
const plugins = [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]

describe('Ubuntu security package inventory', () => {
  it('does not report old or failed inspections as a current empty update list', async () => {
    const wrapper = mount(SecurityUpdates, {props: {operation, now: 1001, online: true, canInspect: true, canRefresh: true}, global: {plugins}})
    expect(wrapper.text()).toContain('No eligible security packages were found in the refreshed indexes.')
    await wrapper.setProps({now: 30000})
    expect(wrapper.text()).toContain('current update availability is unverified')
    expect(wrapper.text()).not.toContain('No eligible security packages')
    await wrapper.setProps({operation: {...operation, status: 'failed', result: {}}})
    expect(wrapper.text()).toContain('latest check did not produce a usable package inventory')
    expect(wrapper.text()).not.toContain('No eligible security packages')
    wrapper.unmount()
  })
  it('shows security updates and dependencies separately and only emits empty fixed actions', async () => {
    const value = {...data, count: 2, packages: [{name: 'libsecret-1-0', installed: '1.0', candidate: '1.1', sha256: 'b'.repeat(64), security: true}, {name: 'dependency', installed: null, candidate: '1.0', sha256: 'c'.repeat(64), security: false}]}
    const wrapper = mount(SecurityUpdates, {props: {operation: {...operation, result: {data: value}}, now: 1001, online: true, canInspect: true, canRefresh: true}, global: {plugins}})
    expect(wrapper.text()).toContain('libsecret-1-0')
    expect(wrapper.text()).toContain('Release dependency')
    const buttons = wrapper.findAll('button')
    await buttons[0]!.trigger('click')
    await buttons[1]!.trigger('click')
    expect(wrapper.emitted('request')?.map(value => value.slice(0, 2))).toEqual([['security_updates', {}], ['refresh_security_updates', {}]])
    await wrapper.setProps({canInspect: false, canRefresh: false})
    expect(buttons.every(button => button.attributes('disabled') !== undefined)).toBe(true)
    wrapper.unmount()
  })
  it('reviews the exact inspected package set and blocks installation when its evidence or access expires', async () => {
    const value = {...data, count: 1, packages: [{name: 'libexample', installed: '1.0', candidate: '1.1', sha256: 'b'.repeat(64), security: true}]}
    const wrapper = mount(SecurityUpdates, {props: {operation: {...operation, result: {data: value}}, now: 1001, online: true, canInspect: true, canRefresh: true, canInstall: true}, global: {plugins}})
    const install = () => wrapper.findAll('button').find(button => button.text() === 'Review updates and reboot')!
    await install().trigger('click')
    expect(wrapper.emitted('request')?.[0]).toEqual(['apply_security_updates', {maintenance_id: expect.stringMatching(/^[a-f0-9]{32}$/), package_fingerprint: value.fingerprint}, 'Ubuntu security updates · 1'])
    for (const changed of [{now: 1121}, {online: false}, {canInstall: false}, {operation: {...operation, result: {data: {...value, index_freshness: 'unverified' as const}}}}]) {
      await wrapper.setProps({now: 1001, online: true, canInstall: true, operation: {...operation, result: {data: value}}, ...changed})
      expect(install().attributes('disabled')).toBeDefined()
      await install().trigger('click')
      expect(wrapper.emitted('request')).toHaveLength(1)
    }
    wrapper.unmount()
  })
})
