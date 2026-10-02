// @vitest-environment jsdom
import {afterEach, beforeEach, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import DevAuthPolicy from './DevAuthPolicy.vue'
import RemoteDevControls from './RemoteDevControls.vue'
import en from '../i18n/locales/en.json'
import api from '../api'
import {startAuthentication} from '@simplewebauthn/browser'
vi.mock('../api', () => ({default: {get: vi.fn(), put: vi.fn(), post: vi.fn(), patch: vi.fn()}}))
vi.mock('@simplewebauthn/browser', () => ({startAuthentication: vi.fn()}))
const global = {plugins: [createI18n({legacy: false, locale: 'en', messages: {en}})]}
const settings = {dev_mode: false, bypass_blocking: false, stealth_mode: false, hidden_packages: []}
const receipt = {device_id: 'tablet', revision: 42, applied_revision: 41, desired: settings, actual: settings, reported_at: '2026-09-24T00:00:00Z', apply_error: '', status: 'pending'}
beforeEach(() => {vi.resetAllMocks(); localStorage.setItem('token', 'login')})
afterEach(() => vi.useRealTimers())

const metadata = [{id: 'passkey', legacy: false}, {id: 'passphrase', legacy: true}, {id: 'ring', legacy: true}]
function orderedPolicies(prefix: string[] = []): string[][] {
  return [...(prefix.length ? [prefix] : []), ...metadata.filter(factor => !prefix.includes(factor.id)).flatMap(factor => orderedPolicies([...prefix, factor.id]))]
}

it('preserves factor order and labels only legacy factors from server metadata', async () => {
  const policy = {factors: ['passkey', 'ring'], available_factors: metadata}
  vi.mocked(api.get).mockResolvedValue({data: {data: policy}})
  vi.mocked(api.put).mockResolvedValue({data: {data: {...policy, factors: ['ring', 'passkey']}}})
  const wrapper = mount(DevAuthPolicy, {global})
  await flushPromises()
  expect(wrapper.findAll('li').map(row => row.text().includes('Legacy'))).toEqual([false, true])
  expect(wrapper.text()).toContain('+ Passphrase(Legacy)')
  await wrapper.get('[aria-label="Move ring up"]').trigger('click')
  await wrapper.get('.btn-primary').trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith('/teacher/dev-controls/policy', {factors: ['ring', 'passkey']})
  wrapper.unmount()
})

it.each(orderedPolicies().map(policy => [policy.join(' → '), policy] as const))('creates and reorders policy %s', async (_, factors) => {
  expect(orderedPolicies()).toHaveLength(15)
  const policy = {factors: ['passkey'], available_factors: metadata}
  vi.mocked(api.get).mockResolvedValue({data: {data: policy}})
  vi.mocked(api.put).mockResolvedValue({data: {data: {...policy, factors}}})
  const wrapper = mount(DevAuthPolicy, {global})
  await flushPromises()
  // The default remains passkey only. Build from metadata, then exercise ordering.
  expect(wrapper.findAll('li')).toHaveLength(1)
  await wrapper.findAll('button').find(button => button.text() === 'Remove')!.trigger('click')
  expect(wrapper.get('.btn-primary').attributes('disabled')).toBeDefined()
  for (const factor of [...factors].reverse()) {
    const label = en.dev_controls[factor as 'passkey' | 'passphrase' | 'ring']
    await wrapper.findAll('button').find(button => button.text().startsWith(`+ ${label}`))!.trigger('click')
  }
  const order = [...factors].reverse()
  for (const [index, factor] of factors.entries()) {
    while (order.indexOf(factor) > index) {
      const from = order.indexOf(factor)
      await wrapper.get(`[aria-label="Move ${factor} up"]`).trigger('click')
      order.splice(from, 1); order.splice(from - 1, 0, factor)
    }
  }
  expect(wrapper.findAll('li').map(row => row.text().includes('Legacy'))).toEqual(factors.map(factor => factor !== 'passkey'))
  await wrapper.get('.btn-primary').trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith('/teacher/dev-controls/policy', {factors})
  wrapper.unmount()
})

it('keeps a dirty draft during polling and uses its original revision for conflict detection', async () => {
  vi.useFakeTimers()
  vi.mocked(api.get).mockResolvedValue({data: {data: receipt}})
  vi.mocked(startAuthentication).mockResolvedValue({} as any)
  vi.mocked(api.post).mockImplementation(async url => ({data: {data: url.endsWith('begin') ? {options: {}, session_key: 'challenge'} : {elevation: 'scoped', expires_at: new Date(Date.now() + 300000).toISOString()}}}) as any)
  vi.mocked(api.patch).mockRejectedValue({response: {data: {error: 'stale_revision'}}})
  const wrapper = mount(RemoteDevControls, {props: {deviceId: 'tablet', blocked: false}, global})
  await flushPromises()
  expect(wrapper.text()).toContain('Pending')
  await wrapper.findAll('input')[0]!.setValue(true)
  vi.mocked(api.get).mockResolvedValue({data: {data: {...receipt, revision: 43}}})
  await vi.advanceTimersByTimeAsync(10000)
  await flushPromises()
  expect((wrapper.findAll('input')[0]!.element as HTMLInputElement).checked).toBe(true)
  await wrapper.get('.btn-primary').trigger('click')
  await flushPromises()
  expect(api.patch).toHaveBeenCalledWith('/teacher/devices/tablet/dev-controls', {expected_revision: 42, settings: {...settings, dev_mode: true}}, {headers: {'X-Dev-Control-Elevation': 'scoped'}})
  expect(wrapper.get('[role="alert"]').text()).toBe(en.dev_controls.stale_revision)
  expect((wrapper.findAll('input')[0]!.element as HTMLInputElement).checked).toBe(false)
  await wrapper.setProps({blocked: true})
  expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
  wrapper.unmount()
})

it('designates and clears the Secure Lock override key', async () => {
  const keys = [{id: 'key-a', name: 'Laptop'}, {id: 'key-b', name: 'YubiKey'}]
  vi.mocked(api.get).mockImplementation(async (url: string) => ({data: {data:
    url === '/auth/passkey/credentials' ? keys
      : url === '/auth/passkey/secure-lock-credential' ? {version: 0, credential_id: null}
      : {factors: ['passkey'], available_factors: metadata}}}))
  vi.mocked(api.put).mockResolvedValueOnce({data: {data: {version: 1, credential_id: 'key-b'}}})
    .mockResolvedValueOnce({data: {data: {version: 2, credential_id: null}}})
  const wrapper = mount(DevAuthPolicy, {global})
  await flushPromises()
  const save = () => wrapper.findAll('button').find(button => button.text() === 'Save override key')!
  expect(save().attributes('disabled')).toBeDefined()
  await wrapper.get('#override-key').setValue('key-b')
  await save().trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith('/auth/passkey/secure-lock-credential', {credential_id: 'key-b'})
  expect(wrapper.text()).toContain('Override key saved.')
  await wrapper.get('#override-key').setValue('')
  await save().trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenLastCalledWith('/auth/passkey/secure-lock-credential', {credential_id: null})
  wrapper.unmount()
})
