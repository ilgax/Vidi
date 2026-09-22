// @vitest-environment jsdom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import Panel from './components/IOSProfileIntegrityPanel.vue'
import en from './i18n/locales/en.json'
import tr from './i18n/locales/tr.json'
import api from './api'
vi.mock('./stores/auth', () => ({ useAuthStore: () => ({ user: { role: 'teacher' }, impersonateUser: null }) }))
vi.mock('./stores/ws', () => ({useWsStore: () => ({on: vi.fn(), off: vi.fn()})}))
vi.mock('./api', () => ({ default: { get: vi.fn(), post: vi.fn() } }))
const wrappers: VueWrapper[] = []
beforeEach(() => {vi.useFakeTimers(); Object.defineProperty(document, 'hidden', {value: false, configurable: true})})
afterEach(() => { vi.useRealTimers(); wrappers.splice(0).forEach(w => w.unmount()); vi.resetAllMocks() })
async function panel(state: string, ownership = 'managed', enabled = true, locale = 'en') {
  vi.mocked(api.get).mockImplementation(async path => path.endsWith('/operations') ? {data: {data: {active: [], items: [], next_cursor: ''}, meta: {server_time: new Date().toISOString()}}} : ({ data: { data: { repair_enabled: enabled, profiles: [{ identifier: 'fixture', ownership, state, repair_needed: true, dimensions: { signer: 'unverified' } }] } } }))
  const w = mount(Panel, { props: { deviceId: 'fixture' }, global: { plugins: [createI18n({ legacy: false, locale, messages: { en, tr } })] } }); wrappers.push(w); await vi.advanceTimersByTimeAsync(300); await flushPromises(); return w
}
it.each(['unknown', 'current', 'pending_repair', 'intentionally_absent'])('does not offer repair for %s even with a contradictory repair flag', async state => {
  const w = await panel(state); expect(w.text()).not.toContain('Repair now'); expect(w.find('select').exists()).toBe(false)
})
it.each(['missing', 'outdated', 'repair_failed'])('offers trusted managed repair for %s', async state => {
  const w = await panel(state); const button = w.findAll('button').find(b => b.text() === 'Repair now')!
  expect(button.attributes('disabled')).toBeUndefined(); await button.trigger('click'); await flushPromises()
  expect(api.post).toHaveBeenCalledExactlyOnceWith('/teacher/devices/fixture/ios/profile-repair', undefined, {headers: {'Idempotency-Key': expect.any(String)}})
})
it('keeps drift visible with repair disabled', async () => {
  const w = await panel('missing', 'managed', false)
  expect(w.text()).toContain('Automatic repair is disabled for this device.')
  expect(w.findAll('button').find(b => b.text() === 'Repair now')!.attributes('disabled')).toBeDefined()
})
it.each(['en', 'tr'])('shows neutral bootstrap warning and unverified signer in %s', async locale => {
  const w = await panel('drifted', 'bootstrap', true, locale)
  expect(w.text()).toContain(locale === 'en' ? 'Vidi enrollment profile changed' : 'Vidi kayıt profili değişti')
  expect(w.text()).toContain(locale === 'en' ? 'Unverified' : 'Doğrulanmamış')
  expect(w.text()).not.toContain(locale === 'en' ? 'Repair now' : 'Şimdi onar')
})
it('refresh requests persistence through the existing status path', async () => {
  const w = await panel('unknown'); await w.findAll('button').find(b => b.text() === 'Refresh status')!.trigger('click'); await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/teacher/devices/fixture/ios/refresh', undefined, {headers: {'Idempotency-Key': expect.any(String)}})
  expect(w.text()).toContain('Awaiting fresh profile inventory')
})
