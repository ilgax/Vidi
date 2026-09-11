// @vitest-environment jsdom
import {describe, expect, it} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import DatabaseInspection from './DatabaseInspection.vue'
import type {DatabaseInspection as Snapshot} from '../databaseInspection'

const data = {
  inspected_at: 1000, inspection_id: 'a'.repeat(32), host_revision: 'current',
  summary: {observed_at: 1000, connections: 20, max_connections: 100, reserved: 3, blocked: 1, idle_transactions: 0, recovering: false, truncated: false, database_bytes: 1000},
  applications: [], tables: [], sessions: [{pid: 123, application: 'vidi-core', state: 'active', target: 'b'.repeat(64), blocking_count: 1, transaction_age_seconds: 100, query_age_seconds: 90, blockers: [], wait_type: 'Lock', can_cancel: true, can_terminate: true}],
} satisfies Snapshot

describe('Database recovery review', () => {
  it('keeps cancellation and termination distinct and disables stale or unauthorized actions', async () => {
    const wrapper = mount(DatabaseInspection, {props: {data, fresh: true, canCancel: true, canTerminate: false}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]}})
    const buttons = wrapper.findAll('button')
    expect(buttons[0]!.text()).toBe('Review query cancellation')
    expect(buttons[1]!.text()).toBe('Review session termination')
    expect(buttons[1]!.attributes('disabled')).toBeDefined()
    await buttons[0]!.trigger('click')
    expect(wrapper.emitted('request')![0]).toEqual(['cancel_database_query', {inspection_id: data.inspection_id, target: data.sessions[0]!.target}, 'vidi-core · PID 123 · Blocks: 1'])
    await wrapper.setProps({fresh: false, canTerminate: true})
    expect(buttons.every(button => button.attributes('disabled') !== undefined)).toBe(true)
    await wrapper.setProps({fresh: true})
    await buttons[1]!.trigger('click')
    expect(wrapper.emitted('request')![1]![0]).toBe('terminate_database_session')
    expect(wrapper.text()).toContain('rolls back its uncommitted work')
    wrapper.unmount()
  })
  it('does not present missing data as zero usage or offer actions for protected clients', () => {
    const plugins = [createI18n({legacy: false, locale: 'tr', messages: {tr: {}}})]
    const empty = mount(DatabaseInspection, {props: {fresh: false, canCancel: false, canTerminate: false}, global: {plugins}})
    expect(empty.find('progress').exists()).toBe(false)
    expect(empty.findAll('button')).toHaveLength(0)
    empty.unmount()
    const protectedSession = mount(DatabaseInspection, {props: {data: {...data, sessions: [{...data.sessions[0]!, application: 'other', can_cancel: false, can_terminate: false}]}, fresh: true, canCancel: true, canTerminate: true}, global: {plugins}})
    expect(protectedSession.findAll('button')).toHaveLength(0)
    expect(protectedSession.text()).toContain('Diğer / korumalı')
    protectedSession.unmount()
  })
})
