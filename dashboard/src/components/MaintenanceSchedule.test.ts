// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import MaintenanceSchedule from './MaintenanceSchedule.vue'
import {operationsApi as api} from '../operations'

vi.mock('../operations', () => ({operationsApi: {get: vi.fn(), post: vi.fn(), put: vi.fn()}, operationsError: (_: unknown, fallback: string) => fallback}))
const initial = {host: 'host', revision: null, approved: false, supported: true, next_at: null, updated: null, timezones: ['UTC', 'Europe/Istanbul'], runs: [], configuration: {enabled: false, timezone: 'UTC', weekdays: [6], start: '03:00', window_minutes: 60}}
const plugins = [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]
const props = {hostId: 'host', hostName: 'Production', elevated: true, recoveryReady: true}

beforeEach(() => {
  vi.resetAllMocks()
  vi.useFakeTimers()
  HTMLDialogElement.prototype.showModal = function() {this.open = true}
  HTMLDialogElement.prototype.close = function() {this.open = false; this.dispatchEvent(new Event('close'))}
  vi.mocked(api.get).mockResolvedValue({data: structuredClone(initial)})
  vi.mocked(api.post).mockResolvedValue({data: {next_at: 1789268400}})
})
afterEach(() => vi.useRealTimers())

describe('Maintenance scheduling', () => {
  it('requires explicit enable review and retries the same request after an unconfirmed save', async () => {
    const wrapper = mount(MaintenanceSchedule, {props, global: {plugins}})
    await flushPromises()
    expect(wrapper.text()).toContain('Automatic maintenance paused')
    expect(api.put).not.toHaveBeenCalled()
    await wrapper.get('input[type=checkbox]').setValue(true)
    await wrapper.get('section > form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('dialog').text()).toContain('Students and teachers temporarily lose service')
    expect(api.put).not.toHaveBeenCalled()
    vi.mocked(api.put).mockRejectedValueOnce(new Error('Lost response'))
    await wrapper.get('dialog button[type=button]').trigger('click')
    await flushPromises()
    const first = vi.mocked(api.put).mock.calls[0]![1] as Record<string, any>
    expect(first.expected_revision).toBeNull()
    expect(first.configuration.enabled).toBe(true)
    expect(first.request_key).toMatch(/^[a-f0-9-]{36}$/)
    expect(wrapper.get('dialog [role=alert]').text()).toContain('response could not be confirmed')
    vi.mocked(api.put).mockResolvedValueOnce({data: {...initial, revision: 'new', approved: true, next_at: 1789268400, configuration: first.configuration}})
    await wrapper.get('dialog button[type=button]').trigger('click')
    await flushPromises()
    expect(vi.mocked(api.put).mock.calls[1]![1]).toEqual(first)
    expect(wrapper.text()).toContain('Automatic maintenance enabled')
    wrapper.unmount()
  })
  it('allows a reviewed pause while the host is offline and recovery codes need setup', async () => {
    vi.mocked(api.get).mockResolvedValueOnce({data: {...initial, supported: false, approved: true, revision: 'old', configuration: {...initial.configuration, enabled: true}}})
    const wrapper = mount(MaintenanceSchedule, {props: {...props, recoveryReady: false}, global: {plugins}})
    await flushPromises()
    expect(wrapper.get('section > form button').attributes('disabled')).toBeDefined()
    await wrapper.get('input[type=checkbox]').setValue(false)
    expect(wrapper.get('section > form button').attributes('disabled')).toBeUndefined()
    await wrapper.get('section > form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('dialog').text()).toContain('Maintenance already underway continues')
    wrapper.unmount()
  })
  it('cannot change schedules without current passkey elevation', async () => {
    const wrapper = mount(MaintenanceSchedule, {props: {...props, elevated: false}, global: {plugins}})
    await flushPromises()
    await wrapper.get('section > form').trigger('submit')
    expect(api.post).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
