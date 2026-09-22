// @vitest-environment jsdom
import {afterEach, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {reactive} from 'vue'
import IOSCompliancePanel from './components/IOSCompliancePanel.vue'
import en from './i18n/locales/en.json'
const api = vi.hoisted(() => ({get: vi.fn(), post: vi.fn()}))
const auth = reactive<{user: {role: string}; impersonateUser: {role: string} | null}>({user: {role: 'dev'}, impersonateUser: null})
const ws = vi.hoisted(() => ({on: vi.fn(), off: vi.fn()}))
vi.mock('./api', () => ({default: api}))
vi.mock('./stores/auth', () => ({useAuthStore: () => auth}))
vi.mock('./stores/ws', () => ({useWsStore: () => ws}))
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })
it('loads only safe state, requires confirmation, and clears revealed secrets', async () => {
  vi.useFakeTimers()
  api.get.mockResolvedValue({data: {data: {freshness: 'never_checked', apps: [], remediation_enabled: false, last_successful_at: null}}})
  api.post.mockResolvedValue({data: {data: {seed: 'fixture-secret', future_slots: []}}})
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  const wrapper = mount(IOSCompliancePanel, {props: {deviceId: 'device-one'}, global: {
    plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})], stubs: {IOSAppRemediationRollout: true},
  }})
  try {
    await vi.advanceTimersByTimeAsync(300); await flushPromises()
    expect(api.get).toHaveBeenCalledExactlyOnceWith('/teacher/devices/device-one/ios/compliance', expect.objectContaining({signal: expect.any(AbortSignal)}))
    const reveal = () => wrapper.findAll('button').find(button => button.text() === en.compliance.reveal)!
    await reveal().trigger('click'); expect(api.post).not.toHaveBeenCalled()
    confirm.mockReturnValue(true); await reveal().trigger('click'); await flushPromises()
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/teacher/devices/device-one/ios/compliance/secret', {action: 'reveal', confirmed: true})
    expect(wrapper.text()).toContain('fixture-secret')
    auth.impersonateUser = {role: 'teacher'}; await flushPromises()
    expect(wrapper.text()).not.toContain('fixture-secret')
    auth.impersonateUser = null; await flushPromises()
    await reveal().trigger('click'); await flushPromises()
    await vi.advanceTimersByTimeAsync(60000)
    expect(wrapper.text()).not.toContain('fixture-secret')
    const incident = ws.on.mock.calls.find(call => call[0] === 'incident_updated')![1]
    api.get.mockClear(); incident({id: 'incident-one'}); incident({id: 'incident-two'})
    await vi.advanceTimersByTimeAsync(300)
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.get.mock.calls[0]![0]).toBe('/teacher/devices/device-one/ios/compliance')
  } finally { wrapper.unmount() }
})
