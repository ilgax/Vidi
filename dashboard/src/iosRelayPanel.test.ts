// @vitest-environment jsdom
import {mount, flushPromises} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {reactive} from 'vue'
import {describe, it, expect, vi, beforeEach} from 'vitest'
import IOSRelayPanel from './components/IOSRelayPanel.vue'
const auth = reactive({effectiveRole: 'teacher', impersonateUser: null as string | null})
vi.mock('./stores/auth', () => ({useAuthStore: () => auth}))
vi.mock('./api', () => ({default: {get: vi.fn(), put: vi.fn()}}))
import api from './api'
const config = {fleet_enabled: false, endpoint: 'https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/', additional_excluded_domains: []}
beforeEach(() => {vi.clearAllMocks(); auth.effectiveRole = 'teacher'; auth.impersonateUser = null; vi.mocked(api.get).mockImplementation(async path => ({data: path.endsWith('network-activity') ? {source: 'unavailable', buckets: [], truncated: false} : path.endsWith('config') ? config : {desired: {mode: 'weaker', override: 'inherit'}, profile_state: 'missing', authentication: 'storage_key_unavailable', health: 'storage_key_unavailable', last_authenticated_at: null}}))})
function mountPanel() {return mount(IOSRelayPanel, {props: {deviceId: 'fixture'}, global: {plugins: [createI18n({legacy: false, locale: 'en'})]}})}
describe('Relay device permissions', () => {
  it.each(['teacher', 'impersonation'])('does not render or fetch diagnostics for %s', async mode => {
    if (mode === 'impersonation') {auth.effectiveRole = 'dev'; auth.impersonateUser = 'teacher-id'}
    const panel = mountPanel(); await flushPromises()
    expect(panel.find('[data-testid="ios-relay"]').exists()).toBe(false)
    expect(api.get).not.toHaveBeenCalled()
    panel.unmount()
  })
  it('lets developers select a device override without hiding it behind a gate', async () => {
    auth.effectiveRole = 'dev'; const panel = mountPanel(); await flushPromises()
    await panel.get('select').setValue('disabled')
    const save = panel.findAll('button').find(b => b.text() === 'Save device setting')!
    await save.trigger('click'); await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/teacher/devices/fixture/relay', {override: 'disabled'})
    expect(panel.find('select').exists()).toBe(true)
    expect(panel.text()).toContain('Relay encrypted storage unavailable')
    expect(panel.text()).not.toContain('canary')
  })
  it('shows the canonical Relay endpoint and both mandatory Vidi roots', async () => {
    auth.effectiveRole = 'dev'; const panel = mountPanel(); await flushPromises()
    const endpoint = panel.findAll('input').map(i => (i.element as HTMLInputElement).value)
      .find(value => value.includes('well-known/masque'))
    expect(endpoint).toContain('relay.vidi.ilgax.dev')
    expect(panel.text()).toContain('vidi.ilgax.dev and all subdomains')
  })
})
