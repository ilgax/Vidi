// @vitest-environment jsdom
import {afterEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import OperationsInputs from './OperationsInputs.vue'
import {operationsApi, type Operation} from '../operations'
import type {ManagementInventory} from '../managementConfiguration'

const data: ManagementInventory = {format: 1, scope: 'production', observed_at: 1000, sources: [], assets: [], unrecognized_count: 0, inputs: [{key: 'origin', type: 'origin', owner: 'executor', source: 'executor_file', workflow: 'host_registration', restart: 'executor', dependencies: [], sensitive: false, saved: {status: 'set', value: 'https://next.example.test'}, loaded: {status: 'set', value: 'https://ops.example.test'}, comparison: 'different'}]}
const operation: Operation = {id: 'inspect', host: 'host', action: 'operations_configuration', status: 'succeeded', created: 1000, arguments: {}, result: {data}}
const plugins = [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]
afterEach(() => vi.restoreAllMocks())

describe('Independent configuration inputs', () => {
  it('distinguishes loaded values and hides failed or uncertain host observations', async () => {
    const wrapper = mount(OperationsInputs, {props: {operation, now: 1005, online: true, canInspect: true}, global: {plugins}})
    expect(wrapper.text()).toContain('Saved and loaded values differ')
    expect(wrapper.text()).toContain('https://next.example.test')
    expect(wrapper.text()).toContain('https://ops.example.test')
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('inspect')).toHaveLength(1)
    await wrapper.setProps({online: false})
    expect(wrapper.text()).toContain('inspection is old')
    for (const status of ['failed', 'unknown', 'running']) {
      await wrapper.setProps({operation: {...operation, status}})
      expect(wrapper.text()).not.toContain('https://ops.example.test')
      expect(wrapper.text()).toContain('No successful input inspection')
    }
    wrapper.unmount()
  })
  it('does not treat verifier saved credentials as loaded or validated', () => {
    const verifier = {...data, scope: 'verifier', inputs: [{...data.inputs[0]!, key: 'R2_SECRET_ACCESS_KEY', owner: 'verifier', type: 'protected', sensitive: true, saved: {status: 'present'}, loaded: {status: 'unobserved'}, comparison: 'unknown'}]}
    const wrapper = mount(OperationsInputs, {props: {operation: {...operation, result: {data: verifier}}, now: 1005, online: true}, global: {plugins}})
    expect(wrapper.text()).toContain('Present; value withheld')
    expect(wrapper.text()).toContain('Unverified')
    expect(wrapper.text()).toContain('do not prove which overrides or credentials')
    expect(wrapper.text()).not.toContain('Saved and loaded values differ')
    wrapper.unmount()
  })
  it('loads manager inputs without a host and clears them after failed refresh', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(1005000)
    const get = vi.spyOn(operationsApi, 'get').mockResolvedValue({data: {...data, scope: 'manager'}})
    const wrapper = mount(OperationsInputs, {props: {manager: true, now: 1000}, global: {plugins}})
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/configuration')
    expect(wrapper.text()).toContain('https://ops.example.test')
    expect(wrapper.text()).not.toContain('inspection is old')
    get.mockRejectedValue(new Error('private-error-canary'))
    await wrapper.get('button').trigger('click'); await flushPromises()
    expect(wrapper.text()).toContain('Input inspection failed')
    expect(wrapper.text()).not.toContain('https://ops.example.test')
    expect(wrapper.text()).not.toContain('private-error-canary')
    wrapper.unmount()
  })
})
