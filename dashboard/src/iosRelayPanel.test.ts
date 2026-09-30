// @vitest-environment jsdom
import {mount, flushPromises} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {describe, it, expect, vi, beforeEach} from 'vitest'
import IOSRelayPanel from './components/IOSRelayPanel.vue'
vi.mock('./api', () => ({default: {get: vi.fn(), put: vi.fn()}}))
import api from './api'
const config = {fleet_enabled: false, endpoint: 'https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/', additional_excluded_domains: []}
beforeEach(() => {vi.clearAllMocks(); vi.mocked(api.get).mockImplementation(async path => ({data: path.endsWith('network-activity') ? {source: 'unavailable', buckets: [], truncated: false} : path.endsWith('config') ? config : {desired: {mode: 'weaker', override: 'inherit'}, profile_state: 'missing', authentication: 'storage_key_unavailable', health: 'storage_key_unavailable', last_authenticated_at: null}}))})
function mountPanel() {return mount(IOSRelayPanel, {props: {deviceId: 'fixture'}, global: {plugins: [createI18n({legacy: false, locale: 'en'})]}})}
describe('Relay internal device panel', () => {
  it('renders and fetches diagnostics whenever the dev-only internal route mounts it', async () => {
    const panel = mountPanel(); await flushPromises()
    expect(panel.find('[data-testid="ios-relay"]').exists()).toBe(true)
    expect(api.get).toHaveBeenCalledWith('/teacher/devices/fixture/relay')
    expect(api.get).toHaveBeenCalledWith('/teacher/devices/fixture/network-activity')
    expect(api.get).toHaveBeenCalledWith('/teacher/relay/config')
    panel.unmount()
  })
  it('lets developers select a device override without hiding it behind a second role gate', async () => {
    const panel = mountPanel(); await flushPromises()
    await panel.get('select').setValue('disabled')
    const save = panel.findAll('button').find(b => b.text() === 'Save device setting')!
    await save.trigger('click'); await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/teacher/devices/fixture/relay', {override: 'disabled'})
    expect(panel.find('select').exists()).toBe(true)
    expect(panel.text()).toContain('Relay encrypted storage unavailable')
    expect(panel.text()).not.toContain('canary')
  })
  it('shows the canonical Relay endpoint and both mandatory Vidi roots', async () => {
    const panel = mountPanel(); await flushPromises()
    const endpoint = panel.findAll('input').map(i => (i.element as HTMLInputElement).value)
      .find(value => value.includes('well-known/masque'))
    expect(endpoint).toContain('relay.vidi.ilgax.dev')
    expect(panel.text()).toContain('vidi.ilgax.dev and all subdomains')
  })
  it('keeps device controls usable when activity is unavailable', async () => {
    vi.mocked(api.get).mockImplementation(async path => {
      if (path.endsWith('network-activity')) throw new Error('unavailable')
      return {data: path.endsWith('config') ? config : {desired: {mode: 'weaker', override: 'enabled'}, profile_state: 'missing', authentication: 'dedicated_pkcs12', health: 'awaiting_first_activity', last_authenticated_at: null}}
    })
    const panel = mountPanel(); await flushPromises()
    expect(panel.find('[role="alert"]').text()).toContain('Relay information or update unavailable')
    expect((panel.get('select').element as HTMLSelectElement).value).toBe('enabled')
    expect(panel.text()).toContain('Waiting for first authenticated activity')
  })
  it('shows the endpoint read-only because the server accepts only the audited value', async () => {
    const panel = mountPanel(); await flushPromises()
    const endpoint = panel.findAll('input').find(i => (i.element as HTMLInputElement).value.includes('well-known/masque'))!
    expect(endpoint.attributes('readonly')).toBeDefined()
    await panel.get('form').trigger('submit'); await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/teacher/relay/config', expect.objectContaining({endpoint: config.endpoint}))
  })
})
