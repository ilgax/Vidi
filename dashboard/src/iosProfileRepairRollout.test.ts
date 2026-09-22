// @vitest-environment jsdom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { reactive } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import IOSProfileIntegrityPanel from './components/IOSProfileIntegrityPanel.vue'
import { useConfirmState } from './composables/useConfirm'
import en from './i18n/locales/en.json'
import tr from './i18n/locales/tr.json'
import api from './api'

const auth = reactive<{ user: { role: string }; impersonateUser: { role: string } | null }>({ user: { role: 'dev' }, impersonateUser: null })
vi.mock('./stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('./stores/ws', () => ({ useWsStore: () => ({ on: vi.fn(), off: vi.fn() }) }))
vi.mock('./api', () => ({ default: { get: vi.fn(), put: vi.fn() } }))
const globalPath = '/teacher/ios-profile-repair'
const devicePath = '/teacher/devices/fixture/ios/profile-repair-setting'
const compliancePath = '/teacher/devices/fixture/ios/profile-integrity'
let globalValue: string, deviceValue: string
const wrappers: VueWrapper[] = []
function effective() { return deviceValue === 'enabled' || (deviceValue === 'inherit' && globalValue === 'enabled') }
async function panel(locale = 'en') {
  const wrapper = mount(IOSProfileIntegrityPanel, { props: { deviceId: 'fixture' }, global: { plugins: [createI18n({ legacy: false, locale, messages: { en, tr } })] } })
  wrappers.push(wrapper)
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
  return wrapper
}
const control = (w: VueWrapper, scope: string) => w.get(`[data-testid="profile-repair-${scope}"]`)
async function save(w: VueWrapper, scope: string, value: string) {
  await control(w, scope).setValue(value)
  await w.findAll('form')[scope === 'global' ? 0 : 1]!.trigger('submit')
  await flushPromises()
}
async function answer(accepted: boolean) {
  const state = useConfirmState()
  expect(state.value).not.toBeNull()
  const resolve = state.value!.resolve
  state.value = null
  resolve(accepted)
  await flushPromises()
}
beforeEach(() => {
  vi.useFakeTimers(); Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  vi.resetAllMocks()
  auth.user = { role: 'dev' }; auth.impersonateUser = null
  globalValue = 'disabled'; deviceValue = 'inherit'
  useConfirmState().value = null
  vi.mocked(api.get).mockImplementation(async path => {
    if (path.endsWith('/operations')) return {data: {data: {active: [], items: [], next_cursor: ''}, meta: {server_time: new Date().toISOString()}}}
    if (path === globalPath) return { data: { data: { value: globalValue } } }
    if (path === devicePath) return { data: { data: { value: deviceValue } } }
    if (path === compliancePath) return { data: { data: { repair_enabled: effective(), profiles: [] } } }
    throw new Error('Unexpected endpoint: ' + path)
  })
  vi.mocked(api.put).mockImplementation(async (path, body) => {
    const { value } = body as { value: string }
    if (path === globalPath) globalValue = value
    else if (path === devicePath) deviceValue = value
    else throw new Error('Unexpected endpoint: ' + path)
    return { data: { data: { value } } }
  })
})
afterEach(() => {
  vi.useRealTimers()
  wrappers.splice(0).forEach(w => w.unmount())
  useConfirmState().value?.resolve(false)
  useConfirmState().value = null
})

it.each(['teacher', 'student', 'impersonated teacher', 'impersonated developer'])('hides both mutation controls from %s and does not request their endpoints', async role => {
  if (role.startsWith('impersonated')) auth.impersonateUser = { role: role === 'impersonated developer' ? 'dev' : 'teacher' }
  else auth.user.role = role
  const w = await panel()
  expect(w.find('[data-testid="profile-repair-rollout"]').exists()).toBe(false)
  expect(w.find('select').exists()).toBe(false)
  expect(api.get).not.toHaveBeenCalledWith(globalPath)
  expect(api.get).not.toHaveBeenCalledWith(devicePath)
})
it('loads both settings for real developers and labels both controls accessibly', async () => {
  const w = await panel()
  expect(api.get).toHaveBeenCalledWith(globalPath)
  expect(api.get).toHaveBeenCalledWith(devicePath)
  expect((control(w, 'global').element as HTMLSelectElement).value).toBe('disabled')
  expect((control(w, 'device').element as HTMLSelectElement).value).toBe('inherit')
  expect(control(w, 'global').element.closest('label')!.textContent).toContain('Global rollout')
  expect(control(w, 'device').element.closest('label')!.textContent).toContain('This device')
})
it.each(['global', 'device'])('requires confirmation for explicit %s enable and reloads backend state after the exact PUT', async scope => {
  const w = await panel()
  vi.mocked(api.get).mockClear()
  await save(w, scope, 'enabled')
  expect(api.put).not.toHaveBeenCalled()
  expect(useConfirmState().value!.message).toContain(scope === 'global' ? 'globally?' : 'this device only?')
  expect(useConfirmState().value!.message).toContain('managed profiles')
  await answer(true)
  expect(api.put).toHaveBeenCalledExactlyOnceWith(scope === 'global' ? globalPath : devicePath, { value: 'enabled' })
  expect(api.get).toHaveBeenCalledWith(globalPath)
  expect(api.get).toHaveBeenCalledWith(devicePath)
  expect(api.get).toHaveBeenCalledWith(compliancePath, {signal: expect.any(AbortSignal)})
  expect(w.get('[data-testid="profile-repair-effective"]').text()).toBe('Effective repair: Enabled')
})
it.each(['global', 'device'])('cancels %s enabling without mutation or optimistic state', async scope => {
  const w = await panel()
  await save(w, scope, 'enabled')
  await answer(false)
  expect(api.put).not.toHaveBeenCalled()
  expect((control(w, scope).element as HTMLSelectElement).value).toBe(scope === 'global' ? 'disabled' : 'inherit')
  expect(w.get('[data-testid="profile-repair-effective"]').text()).toContain('Disabled')
})
it.each([['global', 'disabled'], ['device', 'disabled'], ['device', 'inherit']])('saves %s=%s without confirmation', async (scope, value) => {
  globalValue = 'enabled'; deviceValue = 'enabled'
  const w = await panel()
  await save(w, scope, value)
  expect(useConfirmState().value).toBeNull()
  expect(api.put).toHaveBeenCalledExactlyOnceWith(scope === 'global' ? globalPath : devicePath, { value })
})
it('requires confirmation when a disabled device is explicitly enabled', async () => {
  deviceValue = 'disabled'
  const w = await panel()
  await save(w, 'device', 'enabled')
  expect(api.put).not.toHaveBeenCalled()
  await answer(true)
  expect(api.put).toHaveBeenCalledExactlyOnceWith(devicePath, { value: 'enabled' })
})
it.each(['global', 'device'])('restores confirmed values after a failed %s PUT', async scope => {
  const w = await panel()
  vi.mocked(api.put).mockRejectedValueOnce(new Error('Unavailable'))
  await save(w, scope, 'enabled'); await answer(true)
  expect((control(w, scope).element as HTMLSelectElement).value).toBe(scope === 'global' ? 'disabled' : 'inherit')
  expect(w.get('[data-testid="profile-repair-effective"]').text()).toContain('Disabled')
  expect(w.get('[role="alert"]').text()).toContain('change could not be confirmed')
})
it('uses reloaded values rather than the requested or PUT-returned state', async () => {
  const w = await panel()
  vi.mocked(api.put).mockResolvedValueOnce({ data: { data: { value: 'enabled' } } })
  await save(w, 'global', 'enabled'); await answer(true)
  expect((control(w, 'global').element as HTMLSelectElement).value).toBe('disabled')
  expect(w.get('[data-testid="profile-repair-effective"]').text()).toContain('Disabled')
})
it('blocks duplicate submissions and disables both controls while confirmation or PUT is pending', async () => {
  const w = await panel()
  let finish!: () => void
  vi.mocked(api.put).mockImplementationOnce(() => new Promise(resolve => { finish = () => resolve({ data: { data: { value: 'enabled' } } }) }))
  await save(w, 'global', 'enabled')
  expect(control(w, 'global').attributes('disabled')).toBeDefined()
  expect(control(w, 'device').attributes('disabled')).toBeDefined()
  await w.findAll('form')[0]!.trigger('submit')
  await answer(true)
  await w.findAll('form')[0]!.trigger('submit')
  expect(api.put).toHaveBeenCalledTimes(1)
  finish(); await flushPromises()
  expect(control(w, 'global').attributes('disabled')).toBeUndefined()
})
it.each([
  ['disabled', 'inherit', 'Disabled'], ['enabled', 'inherit', 'Enabled'],
  ['disabled', 'enabled', 'Enabled'], ['enabled', 'disabled', 'Disabled'],
])('shows confirmed global=%s, override=%s and effective=%s', async (g, d, expected) => {
  globalValue = g; deviceValue = d
  const w = await panel()
  expect((control(w, 'global').element as HTMLSelectElement).value).toBe(g)
  expect((control(w, 'device').element as HTMLSelectElement).value).toBe(d)
  expect(w.get('[data-testid="profile-repair-effective"]').text()).toBe('Effective repair: ' + expected)
  await control(w, 'device').setValue(d === 'enabled' ? 'disabled' : 'enabled')
  expect(w.get('[data-testid="profile-repair-effective"]').text()).toBe('Effective repair: ' + expected)
})
it('does not mutate if impersonation starts while confirmation is open', async () => {
  const w = await panel()
  await save(w, 'global', 'enabled')
  auth.impersonateUser = { role: 'dev' }
  await flushPromises(); await answer(true)
  expect(api.put).not.toHaveBeenCalled()
  expect(w.find('[data-testid="profile-repair-rollout"]').exists()).toBe(false)
})
it('disables saving after a failed reload and supports explicit refresh recovery', async () => {
  const w = await panel()
  await save(w, 'global', 'enabled')
  vi.mocked(api.get).mockRejectedValueOnce(new Error('Read unavailable'))
  await answer(true)
  expect(control(w, 'global').attributes('disabled')).toBeDefined()
  expect(w.get('[role="alert"]').text()).toContain('Refresh before saving')
  await w.findAll('button').find(b => b.text() === 'Refresh')!.trigger('click')
  await flushPromises()
  expect(control(w, 'global').attributes('disabled')).toBeUndefined()
  expect((control(w, 'global').element as HTMLSelectElement).value).toBe('enabled')
  expect(w.find('[role="alert"]').exists()).toBe(false)
})
it('renders Turkish controls and confirmation', async () => {
  const w = await panel('tr')
  expect(w.text()).toContain('Genel ayar')
  expect(w.text()).toContain('Bu cihaz')
  await save(w, 'device', 'enabled')
  expect(useConfirmState().value!.message).toContain('yalnızca bu cihaz')
  await answer(false)
})
