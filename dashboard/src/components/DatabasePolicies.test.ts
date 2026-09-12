// @vitest-environment jsdom
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {describe, expect, it} from 'vitest'
import DatabasePolicies from './DatabasePolicies.vue'
import type {DatabasePolicySnapshot} from '../databasePolicies'
import type {Operation} from '../operations'

const data: DatabasePolicySnapshot = {
  format: 1, available: true, observed_at: 1000, inspected_at: 1000, host_revision: 'current', inspection_id: 'a'.repeat(32), fingerprint: 'b'.repeat(32),
  recovering: false, table_supported: true, compression_enabled: true, compression_settings_match: true,
  total_chunks: 40, compressed_chunks: 25, retention_eligible: 4, compression_eligible: 3,
  policies: [{kind: 'retention', days: 30, schedule_seconds: 86400, current_days: 60, current_schedule_seconds: 86400, job_id: 1001, scheduled: false, configuration_match: false, job_supported: true, job_state: 'Paused', last_run: 'Failed', last_started_at: 999, last_success_at: 900, next_start_at: null, total_runs: 8, total_failures: 2, ready: false, can_repair: true}],
}
const operation = {id: 'op', host: 'production', action: 'database_policies', status: 'succeeded', created: 1000, arguments: {}, result: {data}} as Operation
const global = {plugins: [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]}

describe('database policy review', () => {
  it('reviews the inspected policy and its actual age change, then disables stale review', async () => {
    const wrapper = mount(DatabasePolicies, {props: {operation, now: 1000, revision: 'current', online: true, canInspect: true, canRepair: true}, global})
    expect(wrapper.text()).toContain('Failed')
    expect(wrapper.text()).toContain('2 / 8')
    await wrapper.findAll('button')[1]!.trigger('click')
    expect(wrapper.emitted('request')![0]).toEqual(['repair_database_policy', {inspection_id: data.inspection_id, policy: 'retention'}, 'Retention · 60 days → 30 days · Partitions eligible under shipped policy: 4'])
    await wrapper.setProps({now: 1061})
    expect(wrapper.findAll('button')[1]!.attributes('disabled')).toBeDefined()
    await wrapper.setProps({now: 1000, revision: 'changed'})
    expect(wrapper.findAll('button')[1]!.attributes('disabled')).toBeDefined()
  })
  it('keeps job failure visible after configuration repair and hides unavailable snapshots', async () => {
    const repaired = {...operation, action: 'repair_database_policy', result: {data: {...data, policies: data.policies.map(p => ({...p, ready: true, scheduled: true, current_days: 30}))}}}
    const wrapper = mount(DatabasePolicies, {props: {operation: repaired, now: 1000, revision: 'current', online: true, canInspect: true, canRepair: true}, global})
    expect(wrapper.text()).toContain('Policy configured')
    expect(wrapper.text()).toContain('Failed')
    expect(wrapper.text()).toContain('does not prove that a job succeeded')
    await wrapper.setProps({operation: {...operation, status: 'unknown'}})
    expect(wrapper.text()).not.toContain('Policy configured')
    expect(wrapper.findAll('button')).toHaveLength(1)
  })
})
