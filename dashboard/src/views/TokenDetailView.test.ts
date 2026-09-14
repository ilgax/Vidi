// @vitest-environment jsdom
import {afterEach, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import {createMemoryHistory, createRouter} from 'vue-router'
import TokenDetailView from './TokenDetailView.vue'
import api from '../api'
import QRCode from 'qrcode'

afterEach(() => vi.restoreAllMocks())
it.each(['android', 'ios', null])('displays platform and the immutable DNS summary for %s', async platform => {
  const token = {id: 'token', token: 'secret-code', student_id: 'student', expires_at: new Date(Date.now() + 60000).toISOString(), used_at: null,
    target_platform: platform, ios_dns_source: platform === null ? 'legacy' : 'custom',
    ios_dns_config: platform === 'android' ? null : {payload_scope: 'System', dns_protocol: 'HTTPS', include_server_url: true,
      server_url: 'https://mdm.example.test/dns-query', server_addresses: null, include_identity: true, on_demand_action: null,
      supplemental_match_domains: null, allow_failover: null}}
  vi.spyOn(api, 'get').mockImplementation(async path => ({data: {data: String(path).includes('/tokens/') ? token : {name: 'Ada'}}}))
  const qr = vi.spyOn(QRCode, 'toDataURL').mockImplementation((() => Promise.resolve('data:image/png;base64,test')) as any)
  const router = createRouter({history: createMemoryHistory(), routes: [{path: '/tokens/:id', component: TokenDetailView}]})
  await router.push('/tokens/token'); await router.isReady()
  const wrapper = mount(TokenDetailView, {global: {plugins: [router, createI18n({legacy: false, locale: 'en', missingWarn: false, fallbackWarn: false, messages: {en: {}}})]}})
  await flushPromises()
  expect(wrapper.text()).toContain(platform === 'ios' ? 'iPad / iPhone' : platform === 'android' ? 'Android' : 'Legacy token')
  if (platform !== 'android') {
    expect(wrapper.text()).toContain('System · HTTPS')
    expect(wrapper.text()).toContain('ServerAddresses ✗ · OnDemand ✗')
    expect(qr).toHaveBeenCalledWith(expect.stringContaining('/api/mdm/profile/secret-code'), expect.anything())
  } else {
    expect(wrapper.text()).not.toContain('System · HTTPS')
    expect(qr).toHaveBeenCalledWith('secret-code', expect.anything())
    expect(wrapper.find('a[href*="/api/mdm/profile/"]').exists()).toBe(false)
  }
  wrapper.unmount()
})
