// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount, type VueWrapper} from '@vue/test-utils'
import {reactive, ref} from 'vue'
import {createI18n} from 'vue-i18n'
import {createMemoryHistory, createRouter} from 'vue-router'
import WorkspaceNavigation from './components/WorkspaceNavigation.vue'
import CommandMenu from './components/CommandMenu.vue'
import AccountView from './views/AccountView.vue'
import en from './i18n/locales/en.json'

const connect = vi.fn()
const logout = vi.fn().mockResolvedValue(undefined)
const ws = reactive({status: 'disconnected', connect})
vi.mock('./stores/ws', () => ({useWsStore: () => ws}))
vi.mock('./stores/auth', () => ({useAuthStore: () => ({effectiveRole: 'teacher', token: 'sample-token', user: {name: 'Alex', surname: 'Morgan'}, logout})}))
vi.mock('./api', () => ({default: {get: vi.fn().mockResolvedValue({data: {data: []}})}}))
vi.mock('./composables/useTheme', () => ({useTheme: () => ({isDark: ref(false), toggle: vi.fn()})}))
const wrappers: VueWrapper[] = []
beforeEach(() => {
  connect.mockClear(); logout.mockClear(); ws.status = 'disconnected'
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
})
afterEach(() => { for (const wrapper of wrappers.splice(0)) wrapper.unmount(); document.body.innerHTML = '' })
async function render(component: typeof WorkspaceNavigation | typeof CommandMenu | typeof AccountView) {
  const router = createRouter({history: createMemoryHistory(), routes: ['/', '/tokens', '/login'].map(path => ({path, component: {template: '<div />'}}))})
  await router.push('/'); await router.isReady()
  const wrapper = mount(component, {attachTo: document.body, global: {plugins: [router, createI18n({legacy: false, locale: 'en', messages: {en}})], stubs: {IncidentBadge: true}}})
  wrappers.push(wrapper)
  return {wrapper, router}
}

describe('sidebar utilities', () => {
  it('shows reconnect only while disconnected and reconnects with the current token', async () => {
    const {wrapper} = await render(WorkspaceNavigation)
    expect(wrapper.get('[role=status]').text()).toContain('Disconnected')
    await wrapper.get('.sidebar-reconnect').trigger('click')
    expect(connect).toHaveBeenCalledWith('sample-token')
    ws.status = 'connecting'; await flushPromises()
    expect(wrapper.find('[role=status]').exists()).toBe(false)
    ws.status = 'connected'; await flushPromises()
    expect(wrapper.find('[role=status]').exists()).toBe(false)
    ws.status = 'disconnected'; await flushPromises()
    expect(wrapper.get('.sidebar-reconnect').text()).toBe('Reconnect')
  })

  it('exposes search and collapse controls without a workspace card', async () => {
    const {wrapper} = await render(WorkspaceNavigation)
    expect(wrapper.find('.workspace-label').exists()).toBe(false)
    expect(wrapper.find('[aria-label="Logout"]').exists()).toBe(false)
    await wrapper.get('[aria-label="Search pages…"]').trigger('click')
    expect(wrapper.emitted('search')).toHaveLength(1)
    await wrapper.get('[aria-label="Hide sidebar"]').trigger('click')
    expect(wrapper.emitted('collapse')).toHaveLength(1)
    expect(wrapper.get('[aria-label="Hide sidebar"]').attributes('aria-expanded')).toBe('true')
  })

  it('logs out through Account using the existing session cleanup and login route', async () => {
    const {wrapper, router} = await render(AccountView)
    await flushPromises()
    await wrapper.get('.btn-secondary').trigger('click'); await flushPromises()
    expect(logout).toHaveBeenCalledOnce()
    expect(router.currentRoute.value.path).toBe('/login')
  })

  it('keeps keyboard search working independently of visible sidebar controls', async () => {
    const {wrapper, router} = await render(CommandMenu)
    window.dispatchEvent(new KeyboardEvent('keydown', {key: 'k', ctrlKey: true, cancelable: true})); await flushPromises()
    expect(document.querySelector('dialog')?.open).toBe(true)
    expect(document.activeElement?.getAttribute('placeholder')).toBe('Search pages…')
    expect(wrapper.emitted('open')).toHaveLength(1)
    const input = document.querySelector('input')!
    input.value = 'Add devices'; input.dispatchEvent(new Event('input', {bubbles: true})); await flushPromises()
    document.querySelector('form')!.dispatchEvent(new Event('submit', {bubbles: true, cancelable: true})); await flushPromises()
    expect(router.currentRoute.value.path).toBe('/tokens')
    expect(document.querySelector('dialog')?.open).toBe(false)
  })

  it('leaves an existing modal workflow in control of keyboard focus', async () => {
    await render(CommandMenu)
    const modal = document.createElement('dialog'); modal.setAttribute('open', ''); document.body.append(modal)
    window.dispatchEvent(new KeyboardEvent('keydown', {key: 'k', metaKey: true, cancelable: true})); await flushPromises()
    expect(document.querySelector('.command-dialog')?.hasAttribute('open')).toBe(false)
  })
})
