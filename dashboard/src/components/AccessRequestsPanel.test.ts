// @vitest-environment jsdom
import { mount, flushPromises } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { afterEach, describe, expect, it, vi } from 'vitest'
import AccessRequestsPanel from './AccessRequestsPanel.vue'
import en from '../i18n/locales/en.json'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/ws', () => ({useWsStore: () => ({on: vi.fn(), off: vi.fn()})}))
const item = { id: 'request', student_name: 'Student', app_label: 'Video', device_name: 'Tablet', package_name: 'com.video.app', reason: 'schoolwork', student_message: '<script>student message</script>', requested_duration: '30m', created_at: new Date().toISOString(), expires_at: new Date(Date.now() + 1800000).toISOString(), status: 'pending', grant: null }
let wrapper: ReturnType<typeof mount>
afterEach(() => { wrapper?.unmount(); vi.resetAllMocks() })
async function render() {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/blocks', component: AccessRequestsPanel }] })
  await router.push('/blocks?tab=requests&request=request')
  wrapper = mount(AccessRequestsPanel, { global: { plugins: [router, createI18n({ legacy: false, locale: 'en', messages: { en } })] } })
  await new Promise(resolve => setTimeout(resolve, 350))
  await flushPromises()
}
describe('access request actions', () => {
  it('uses the API envelope and applies the current resolved state returned by a competing teacher', async () => {
    mocks.get.mockResolvedValue({ data: { data: [item], meta: {server_time: new Date().toISOString()} } })
    const denied = { ...item, status: 'denied', resolved_at: item.created_at }
    mocks.post.mockResolvedValue({ data: { data: denied } })
    await render()
    expect(wrapper.text()).toContain(item.student_message)
    expect(wrapper.find('script').exists()).toBe(false)
    mocks.get.mockResolvedValue({ data: { data: [denied], meta: {server_time: new Date().toISOString()} } })
    await wrapper.findAll('button').find(b => b.text() === 'Approve 30 minutes')!.trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/teacher/access-requests/request', { action: 'approve', requested_duration: '30m' })
    expect(wrapper.text()).toContain('Denied')
    expect(wrapper.findAll('button').some(b => b.text().startsWith('Approve'))).toBe(false)
  })
  it('opens expired notifications read-only and fetches a request outside the first page', async () => {
    mocks.get.mockResolvedValueOnce({ data: { data: [], meta: {server_time: new Date().toISOString()} } }).mockResolvedValueOnce({ data: { data: [{ ...item, status: 'expired' }] } })
    await render()
    expect(mocks.get).toHaveBeenLastCalledWith('/teacher/access-requests', { signal: expect.any(AbortSignal), params: { request: 'request' } })
    expect(wrapper.text()).toContain('Expired')
    expect(wrapper.findAll('button').some(b => b.text().startsWith('Approve'))).toBe(false)
  })
})
