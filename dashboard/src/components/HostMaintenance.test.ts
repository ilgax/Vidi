// @vitest-environment jsdom
import {describe, expect, it, vi} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import HostMaintenance from './HostMaintenance.vue'
import type {MaintenanceObservation, Operation} from '../operations'

const current = {id: 'a'.repeat(32), release: 'v1.4.2', created: 1000, updated: 1100, stage: 'ready', reboot_confirmed: true, local_completed_at: 1100} satisfies NonNullable<MaintenanceObservation['current']>
const data: MaintenanceObservation = {supported: true, os: 'Ubuntu 24.04', reboot_required: true, current}
const plugins = [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]

describe('Host maintenance', () => {
  it('reviews database restart separately and preserves unconfirmed recovery evidence', async () => {
    vi.spyOn(crypto, 'randomUUID').mockReturnValue('11111111-2222-3333-4444-555555555555')
    const snapshot: MaintenanceObservation = {...data, current: {...current, kind: 'database_restart', reboot_confirmed: false, database_restart_confirmed: true}}
    const wrapper = mount(HostMaintenance, {props: {data: snapshot, fresh: true, canReboot: true, canRecover: true, canRestart: true}, global: {plugins}})
    const restart = wrapper.findAll('button').find(button => button.text() === 'Review database restart')!
    await restart.trigger('click')
    expect(wrapper.emitted('request')![0]!.slice(0, 2)).toEqual(['restart_database', {maintenance_id: '11111111222233334444555555555555'}])
    expect(wrapper.text()).toContain('A new PostgreSQL process was confirmed.')
    expect(wrapper.text()).not.toContain('Service recovery did not confirm a new host boot.')
    await wrapper.setProps({data: {...snapshot, current: {...snapshot.current!, database_restart_confirmed: false}}})
    expect(wrapper.text()).toContain('Services recovered; a database restart was not confirmed.')
    await wrapper.setProps({fresh: false})
    expect(restart.attributes('disabled')).toBeDefined()
    await wrapper.setProps({fresh: true, data: {...snapshot, current: {...snapshot.current!, stage: 'recovery_required'}}})
    expect(restart.attributes('disabled')).toBeDefined()
    vi.restoreAllMocks()
    wrapper.unmount()
  })
  it('does not label an expired start window as completed service recovery', () => {
    const wrapper = mount(HostMaintenance, {props: {data: {...data, current: {...current, window_skipped: true}}, fresh: true, canReboot: true, canRecover: true}, global: {plugins}})
    expect(wrapper.text()).toContain('Start window closed; services were left running')
    expect(wrapper.text()).not.toContain('Local services recovered')
    expect(wrapper.text()).not.toContain('Local service recovery completed')
    wrapper.unmount()
  })
  it('keeps cleanup failure separate from recovered services and uses the same recovery identity', async () => {
    const snapshot: MaintenanceObservation = {...data, current: {...current, kind: 'security_updates', package_cleanup: 'unavailable'}}
    const wrapper = mount(HostMaintenance, {props: {data: snapshot, fresh: true, canReboot: false, canRecover: true}, global: {plugins}})
    expect(wrapper.text()).toContain('Local services recovered')
    expect(wrapper.text()).toContain('Recovery storage cleanup needs attention')
    await wrapper.findAll('button')[1]!.trigger('click')
    expect(wrapper.emitted('request')![0]!.slice(0, 2)).toEqual(['resume_host_maintenance', {maintenance_id: current.id}])
    await wrapper.setProps({data: {...snapshot, current: {...snapshot.current!, package_cleanup: 'complete'}}})
    expect(wrapper.text()).toContain('Recovery storage checked')
    await wrapper.setProps({fresh: false})
    expect(wrapper.text()).toContain('Recovery storage cleanup is unverified')
    expect(wrapper.text()).not.toContain('Recovery storage checked')
    wrapper.unmount()
  })
  it('reviews a new reboot identity but recovers the exact retained identity', async () => {
    vi.spyOn(crypto, 'randomUUID').mockReturnValue('11111111-2222-3333-4444-555555555555')
    const wrapper = mount(HostMaintenance, {props: {data, fresh: true, canReboot: true, canRecover: true}, global: {plugins}})
    const [reboot, recover] = wrapper.findAll('button')
    await reboot!.trigger('click')
    expect(wrapper.emitted('request')![0]!.slice(0, 2)).toEqual(['reboot_host', {maintenance_id: '11111111222233334444555555555555'}])
    await recover!.trigger('click')
    expect(wrapper.emitted('request')![1]!.slice(0, 2)).toEqual(['resume_host_maintenance', {maintenance_id: current.id}])
    await wrapper.setProps({data: {...data, current: {...current, stage: 'recovery_required'}}})
    expect(reboot!.attributes('disabled')).toBeDefined()
    expect(recover!.attributes('disabled')).toBeUndefined()
    await wrapper.setProps({fresh: false})
    expect(recover!.attributes('disabled')).toBeDefined()
    vi.restoreAllMocks()
    wrapper.unmount()
  })
  it('does not treat local recovery or another operation as independent success', async () => {
    const operation: Operation = {id: 'op', host: 'host', action: 'reboot_host', status: 'running', created: 1000, arguments: {maintenance_id: current.id}, result: {}}
    const wrapper = mount(HostMaintenance, {props: {data, operation, fresh: true, canReboot: false, canRecover: false}, global: {plugins}})
    expect(wrapper.text()).toContain('Independent service checks: Waiting for fresh checks')
    await wrapper.setProps({operation: {...operation, result: {public_checks: {status: 'passed', local_services_healthy: true, public_endpoints_healthy: true, started_at: 1100, observed_at: 1150}}}})
    expect(wrapper.text()).toContain('Independent service checks: Passed')
    await wrapper.setProps({operation: {...operation, arguments: {maintenance_id: 'b'.repeat(32)}}})
    expect(wrapper.text()).toContain('Independent service checks: Waiting for fresh checks')
    wrapper.unmount()
  })
  it('keeps missing or corrupt maintenance observations unavailable', () => {
    for (const snapshot of [undefined, {...data, receipt_unavailable: true}, {...data, supported: false}] as (MaintenanceObservation | undefined)[]) {
      const wrapper = mount(HostMaintenance, {props: {data: snapshot, fresh: true, canReboot: true, canRecover: true}, global: {plugins}})
      expect(wrapper.findAll('button')).toHaveLength(0)
      wrapper.unmount()
    }
  })
})
