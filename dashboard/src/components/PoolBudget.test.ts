// @vitest-environment jsdom
import {describe, expect, it} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import PoolBudget from './PoolBudget.vue'
import {poolKeys, type PoolBudgetSnapshot} from '../poolBudget'
import type {Operation} from '../operations'

const values = [5, 5, 12, 2, 5, 8]
const rows = poolKeys.map((key, i) => ({key, service: ['admin','admin','core','core','dns','mdm'][i]!, value: values[i]!, replicas: 1, source: 'configured' as const}))
const data: PoolBudgetSnapshot = {format: 1, inspection_id: 'a'.repeat(32), host_revision: 'r1', observed_at: 1000, configured: {rows, total: 37}, proposed: {rows, total: 37}, running: {rows: [], total: null}, live: {maximum: 100, reserved: 3, used: 12, started: '1', recovering: false}, headroom: 20, usable: 97, safe: true, changes: Object.fromEntries(rows.map(row => [row.key, String(row.value)]))}
const operation: Operation = {id: 'op', host: 'host', action: 'pool_budget', status: 'succeeded', created: 1000, arguments: {changes: {}}, result: {data}}
const plugins = [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]
const props = {operation, now: 1005, online: true, revision: 'r1', canInspect: true, canApply: true}

describe('Pool budget review', () => {
  it('shows an invalid current budget as unverified while retaining a reviewable replacement', async () => {
    const unknown = {...data, configured: {rows: rows.map(row => row.key === 'CORE_DB_MAX_CONNS' ? {...row, value: null, source: 'invalid' as const} : row), total: null}}
    const wrapper = mount(PoolBudget, {props: {...props, operation: {...operation, result: {data: unknown}}}, global: {plugins}})
    expect(wrapper.text()).toContain('Unverified → 12')
    expect(wrapper.text()).not.toContain('null')
    expect(wrapper.findAll('button').find(button => button.text() === 'Apply reviewed budget')!.attributes('disabled')).toBeUndefined()
    await wrapper.setProps({operation: {...operation, result: {data: {...unknown, proposed: unknown.configured, safe: false}}}})
    expect(wrapper.text()).toContain('Unverified + 20 operational reserve')
    expect(wrapper.text()).toContain('Unverified → Unverified')
    expect(wrapper.findAll('button').find(button => button.text() === 'Apply reviewed budget')!.attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })
  it('requires a fresh preview after input changes and submits only the reviewed identity', async () => {
    const wrapper = mount(PoolBudget, {props, global: {plugins}})
    expect(wrapper.text()).toContain('37 + 20 operational reserve')
    expect(wrapper.text()).toContain('Budget from running container settings: Unverified')
    const apply = wrapper.findAll('button').find(button => button.text() === 'Apply reviewed budget')!
    await apply.trigger('click')
    expect(wrapper.emitted('request')![0]!.slice(0,2)).toEqual(['apply_pool_budget', {inspection_id: data.inspection_id}])
    await wrapper.get('input[aria-label="Core connections"]').setValue('15')
    expect(apply.attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('request')![1]!.slice(0,2)).toEqual(['pool_budget', {changes: {...data.changes, CORE_DB_MAX_CONNS: '15'}}])
    await wrapper.setProps({operation: {...operation, result: {data: {...data, inspection_id: 'b'.repeat(32), changes: {...data.changes, CORE_DB_MAX_CONNS: '15'}}}}})
    expect(apply.attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })
  it('blocks expired, changed, offline and unsafe reviews', async () => {
    const wrapper = mount(PoolBudget, {props, global: {plugins}})
    for (const changed of [{now: 1061}, {now: 1005, revision: 'r2'}, {revision: 'r1', online: false}, {online: true, operation: {...operation, result: {data: {...data, safe: false}}}}]) {
      await wrapper.setProps(changed)
      expect(wrapper.findAll('button').find(button => button.text() === 'Apply reviewed budget')!.attributes('disabled')).toBeDefined()
    }
    wrapper.unmount()
  })
  it('never displays a failed or uncertain operation as a successful budget inspection', async () => {
    const wrapper = mount(PoolBudget, {props, global: {plugins}})
    for(const status of ['unknown','failed','running']) {
      await wrapper.setProps({operation: {...operation, status}})
      expect(wrapper.text()).toContain('A successful budget inspection is required')
      expect(wrapper.text()).not.toContain('Reviewed budget fits')
      expect(wrapper.findAll('button')).toHaveLength(1)
    }
    wrapper.unmount()
  })
})
