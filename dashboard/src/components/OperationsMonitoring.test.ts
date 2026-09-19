// @vitest-environment jsdom
import {afterEach, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import OperationsMonitoring from './OperationsMonitoring.vue'
import {operationsApi} from '../operations'

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
})

it('shows acceptance only for the current issue and its actual acceptance time', async () => {
  const health = {id: 'host:1', status: 'attention', observed: 100423, notified: 100423, notified_status: 'attention', accepted_at: 100061, notification_accepted: false, details: {name: 'Host', issues: ['executor_heartbeat_missing']}}
  vi.spyOn(operationsApi, 'get').mockImplementation(async () => ({data: {probes: [], health: [{...health}], webhook_configured: true}}))
  const wrapper = mount(OperationsMonitoring, {global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]}})
  await flushPromises()
  expect(wrapper.text()).toContain('Notification acceptance unconfirmed for this state')
  expect(wrapper.text()).not.toContain('Notification provider accepted:')
  health.notification_accepted = true
  await wrapper.get('button').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain(`Notification provider accepted: ${new Date(100061000).toLocaleString('en')}`)
  expect(wrapper.text()).not.toContain(`Notification provider accepted: ${new Date(100423000).toLocaleString('en')}`)
  wrapper.unmount()
})

it('suggests the canonical Vidi health endpoint for public probes', async () => {
  vi.stubEnv('VITE_VIDI_ORIGIN', 'https://vidi.example.com')
  vi.spyOn(operationsApi, 'get').mockImplementation(async () => ({
    data: {probes: [{name: 'App', url: 'https://existing.example/health'}], health: [], webhook_configured: false},
  }))
  const wrapper = mount(OperationsMonitoring, {global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]}})
  await flushPromises()
  const placeholder = wrapper.get('input[type="url"]').attributes('placeholder')
  expect(placeholder).toBe('https://vidi.example.com/api/health')
  expect(placeholder).not.toContain('panel.example.com')
  wrapper.unmount()
})
