// @vitest-environment jsdom
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, expect, it, vi } from 'vitest'
import IOSAppRemediationStatus from './components/IOSAppRemediationStatus.vue'
import en from './i18n/locales/en.json'
import type { IOSAppRemediation } from './iosAppRemediation'
const post = vi.hoisted(() => vi.fn())
vi.mock('./api', () => ({ default: { post } }))
const exhausted: IOSAppRemediation = { id: 'episode', state: 'exhausted', rejection_count: 3, automatic_attempts_exhausted: true, manual_attempt: false, retry_available: true }
function panel(remediation = exhausted) {
  return mount(IOSAppRemediationStatus, { props: { remediation, deviceId: 'device' }, global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })] } })
}
beforeEach(() => { post.mockReset() })
it('shows three declines and allows only one explicitly requested retry', async () => {
  let finish!: () => void
  post.mockImplementation(() => new Promise<void>(resolve => { finish = resolve }))
  const wrapper = panel()
  expect(wrapper.text()).toContain('Automatic removal declined 3 times')
  await wrapper.get('button').trigger('click')
  await wrapper.get('button').trigger('click')
  expect(post).toHaveBeenCalledExactlyOnceWith('/teacher/devices/device/ios/remediations/episode/retry')
  finish(); await flushPromises()
  expect(wrapper.emitted('retried')).toHaveLength(1)
  expect(wrapper.get('button').attributes('disabled')).toBeDefined()
  wrapper.unmount()
})
it('keeps ordinary pending states calm and does not offer premature retries', () => {
  for (const state of ['confirming', 'management_requested', 'awaiting_user']) {
    const wrapper = panel({ ...exhausted, state, rejection_count: 0, automatic_attempts_exhausted: false, retry_available: false })
    expect(wrapper.find('button').exists()).toBe(false)
    expect(wrapper.text()).not.toMatch(/failed|declined|error/i)
    wrapper.unmount()
  }
})
it('shows wall-clock retry time without offering manual retry', () => {
  const wrapper = panel({ ...exhausted, state: 'rejected', rejection_count: 2, automatic_attempts_exhausted: false, retry_available: false, next_retry_at: '2026-09-16T15:00:00Z' })
  expect(wrapper.text()).toContain('Management declined 2 times')
  expect(wrapper.text()).toContain('Next automatic retry')
  expect(wrapper.find('button').exists()).toBe(false)
})
it('retains exhaustion on manual attempts and handles API rejection', async () => {
  post.mockRejectedValue(new Error('Conflict'))
  const wrapper = panel({ ...exhausted, manual_attempt: true, rejection_count: 4 })
  expect(wrapper.text()).toContain('automatic retries remain exhausted')
  await wrapper.get('button').trigger('click'); await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toContain('Retry could not be started')
  expect(wrapper.emitted('retried')).toBeUndefined()
})
