// @vitest-environment jsdom
import {afterEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {createRouter, createMemoryHistory} from 'vue-router'
import IssueTokenDialog from './IssueTokenDialog.vue'
import IOSDNSDefaults from './IOSDNSDefaults.vue'
import IOSDNSConfigEditor from './IOSDNSConfigEditor.vue'
import api from '../api'
import {dnsPreview, type IOSDNSConfig} from '../iosDnsConfig'

const config: IOSDNSConfig = {payload_scope: 'System', dns_protocol: 'HTTPS', include_server_url: true,
  server_addresses: ['23.94.105.198'], include_identity: true, on_demand_action: 'Connect', supplemental_match_domains: null, allow_failover: null}
const defaults = {config, safe_default: config, managed_server_url: 'https://mdm.example.test/dns-query', preview: ''}
const wrappers: ReturnType<typeof mount>[] = []
afterEach(() => { for (const wrapper of wrappers) wrapper.unmount(); wrappers.length = 0; vi.restoreAllMocks() })
function setup(component: any, props = {}, locale = 'en') {
  const router = createRouter({history: createMemoryHistory(), routes: [{path: '/tokens/:id', component: {template: '<div />'}}]})
  const i18n = createI18n({legacy: false, locale, missingWarn: false, fallbackWarn: false, messages: {en: {}, tr: {}}})
  const wrapper = mount(component, {props: {developer: true, ...props}, attachTo: document.body, global: {plugins: [router, i18n]}})
  wrappers.push(wrapper)
  return wrapper
}
async function iosDialog() {
  vi.spyOn(api, 'get').mockResolvedValue({data: {data: defaults}})
  const wrapper = setup(IssueTokenDialog, {studentId: 'student', studentName: 'Ada'})
  await wrapper.get('input[value="ios"]').setValue()
  await flushPromises()
  return wrapper
}
describe('iOS DNS enrollment', () => {
  it('labels platform choices and the DNS action in Turkish', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({data: {data: defaults}})
    const wrapper = setup(IssueTokenDialog, {studentId: 'student'}, 'tr')
    expect(wrapper.get('input[value="android"]').element.closest('label')?.textContent).toBe('Android')
    expect(wrapper.get('input[value="ios"]').element.closest('label')?.textContent).toBe('iPad / iPhone')
    await wrapper.get('input[value="ios"]').setValue()
    await flushPromises()
    expect(wrapper.findComponent(IOSDNSConfigEditor).findAll('label').some(label => label.text() === 'EylemConnect')).toBe(true)
  })
  it('hides Apple controls on Android and sends no DNS configuration', async () => {
    const get = vi.spyOn(api, 'get')
    const post = vi.spyOn(api, 'post').mockResolvedValue({data: {data: {id: 'issued'}}})
    const wrapper = setup(IssueTokenDialog, {studentId: 'student'})
    expect(wrapper.findComponent(IOSDNSConfigEditor).exists()).toBe(false)
    expect(wrapper.text()).not.toContain('ServerAddresses')
    expect(get).not.toHaveBeenCalled()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(post).toHaveBeenCalledWith('/teacher/tokens', {student_id: 'student', expires_in_minutes: 15, target_platform: 'android'})
  })
  it('loads the current default and leaves default resolution to token creation', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({data: {data: {id: 'issued'}}})
    const wrapper = await iosDialog()
    expect(api.get).toHaveBeenCalledWith('/teacher/ios-dns-config')
    expect(wrapper.findComponent(IOSDNSConfigEditor).props('modelValue')).toEqual(config)
    expect(wrapper.text()).toContain('Default configuration')
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(post).toHaveBeenCalledWith('/teacher/tokens', {student_id: 'student', expires_in_minutes: 15, target_platform: 'ios'})
  })
  it('sends custom options, including true omission and false failover', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({data: {data: {id: 'issued'}}})
    const wrapper = await iosDialog()
    await wrapper.get('[data-dns="addresses"]').setValue(false)
    await wrapper.get('[data-dns="ondemand"]').setValue(false)
    await wrapper.get('[data-dns="failover"]').setValue(true)
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(post).toHaveBeenCalledWith('/teacher/tokens', expect.objectContaining({target_platform: 'ios',
      ios_dns_config: {...config, server_addresses: null, on_demand_action: null, allow_failover: false}}))
  })
  it('resets custom state to the fetched default', async () => {
    const wrapper = await iosDialog()
    await wrapper.get('[data-dns="identity"]').setValue(false)
    const reset = wrapper.findAll('button').find(button => button.text() === 'Reset to default')!
    await reset.trigger('click')
    expect(wrapper.findComponent(IOSDNSConfigEditor).props('modelValue')).toEqual(config)
    expect(wrapper.text()).toContain('Default configuration')
  })
  it('keeps keyboard focus within the modal with iOS selected and customization collapsed', async () => {
    const wrapper = await iosDialog()
    const radio = wrapper.get('input[value="ios"]')
    ;(radio.element as HTMLInputElement).focus()
    await radio.trigger('keydown', {key: 'Tab', shiftKey: true})
    expect(document.activeElement).toBe(wrapper.get('button[type="submit"]').element)
    await wrapper.get('button[type="submit"]').trigger('keydown', {key: 'Tab'})
    expect(document.activeElement).toBe(radio.element)
  })
  it('does not carry custom iOS settings into an Android token', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({data: {data: {id: 'issued'}}})
    const wrapper = await iosDialog()
    await wrapper.get('[data-dns="identity"]').setValue(false)
    await wrapper.get('input[value="android"]').setValue()
    expect(wrapper.findComponent(IOSDNSConfigEditor).exists()).toBe(false)
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(post.mock.calls[0]![1]).not.toHaveProperty('ios_dns_config')
  })
  it('blocks iOS creation after a failed default read and permits retry', async () => {
    vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('failed')).mockResolvedValueOnce({data: {data: defaults}})
    const post = vi.spyOn(api, 'post')
    const wrapper = setup(IssueTokenDialog, {studentId: 'student'})
    await wrapper.get('input[value="ios"]').setValue(); await flushPromises()
    await wrapper.get('form').trigger('submit')
    expect(post).not.toHaveBeenCalled()
    await wrapper.findAll('button').find(button => button.text() === 'Retry')!.trigger('click'); await flushPromises()
    expect(wrapper.findComponent(IOSDNSConfigEditor).exists()).toBe(true)
  })
  it('previews false as a boolean and omits disabled keys completely', () => {
    const xml = dnsPreview({...config, server_addresses: null, on_demand_action: null, allow_failover: false}, defaults.managed_server_url)
    expect(xml).not.toContain('ServerAddresses')
    expect(xml).not.toContain('OnDemandRules')
    expect(xml).toContain('<key>AllowFailover</key><false/>')
    expect(xml).toContain('GENERATED-VIDI-IDENTITY-UUID')
  })
  it('saves global defaults through developer API and resets the draft explicitly', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({data: {data: defaults}})
    const put = vi.spyOn(api, 'put').mockResolvedValue({data: {data: defaults}})
    const wrapper = setup(IOSDNSDefaults); await flushPromises()
    await wrapper.get('[data-dns="addresses"]').setValue(false)
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(put).toHaveBeenCalledWith('/dev/ios-dns-config', {...config, server_addresses: null}, {_skipImpersonate: true})
    expect(wrapper.text()).toContain('Default saved')
    await wrapper.get('[data-dns="identity"]').setValue(false)
    await wrapper.findAll('button').find(button => button.text() === 'Reset to initial default')!.trigger('click')
    expect(wrapper.findComponent(IOSDNSConfigEditor).props('modelValue')).toEqual(config)
    expect(put).toHaveBeenCalledTimes(1)
  })
})

describe('DNS v2 developer boundary', () => {
  it('lets teachers issue iOS tokens without seeing or loading diagnostics', async () => {
    const get = vi.spyOn(api, 'get')
    const post = vi.spyOn(api, 'post').mockResolvedValue({data: {data: {id: 'issued'}}})
    const wrapper = setup(IssueTokenDialog, {studentId: 'student', developer: false})
    await wrapper.get('input[value="ios"]').setValue(); await flushPromises()
    expect(wrapper.findComponent(IOSDNSConfigEditor).exists()).toBe(false)
    expect(get).not.toHaveBeenCalled()
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(post).toHaveBeenCalledWith('/teacher/tokens', {student_id: 'student', target_platform: 'ios', expires_in_minutes: 15})
  })
  it('previews v2 with a redacted credential and captive probe', () => {
    const xml = dnsPreview({...config, auth_mode: 'url_credential_v2', include_identity: false, server_addresses: null, url_string_probe: 'http://captive.apple.com/hotspot-detect.html'}, 'https://dns.example.test/dns-query')
    expect(xml).toContain('/{device_id}/[REDACTED]')
    expect(xml).toContain('URLStringProbe')
    expect(xml).not.toContain('PayloadCertificateUUID')
    expect(xml).not.toContain('ServerAddresses')
  })
})
