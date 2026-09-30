// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { defineComponent, ref } from 'vue'
import en from './i18n/locales/en.json'
import OverflowMenu from './components/OverflowMenu.vue'
import UiDialog from './components/UiDialog.vue'
import UiTabs from './components/UiTabs.vue'
import IncidentRow from './components/IncidentRow.vue'
import IncidentSummary from './components/IncidentSummary.vue'
import IncidentDrawer from './components/IncidentDrawer.vue'
import StudentDetailView from './views/StudentDetailView.vue'
import StudentsView from './views/StudentsView.vue'
import ConfirmModal from './components/ConfirmModal.vue'
import BlocksView from './views/BlocksView.vue'
import { useConfirmState } from './composables/useConfirm'
import type { Incident } from './incidents'

const { get, post, put, remove, ws } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), remove: vi.fn(), ws: { status: 'disconnected', on: vi.fn(), off: vi.fn(), pendingCount: 0 } }))
vi.mock('./api', () => ({ default: { get, post, put, delete: remove } }))
vi.mock('./stores/ws', () => ({ useWsStore: () => ws }))
vi.mock('./stores/auth', () => ({ useAuthStore: () => ({ effectiveRole: 'teacher', user: { id: 'teacher', role: 'teacher' } }) }))
const i18n = () => createI18n({ legacy: false, locale: 'en', messages: { en } })
const incident: Incident = { id: 'alert-one', type: 'vpn_offline', audience: 'teacher', component: 'device', severity: 'critical', state: 'active', student_id: 'student-one', device_id: 'device-one', student_name: 'Ada Yılmaz', device_name: 'Galaxy Tab S9', first_seen_at: new Date().toISOString(), last_seen_at: new Date().toISOString(), resolved_at: null, healthy_since: null, acknowledged: false, requires_attention: true, suppressed: false, suppression_reason: '', occurrence_count: 1, recovery_count: 0, affected_count: 0, impacted: true, root_id: null, version: 1 }
const student = { id: 'student-one', name: 'Ada', surname: 'Yılmaz', is_active: true }
const device = { id: 'device-one', student_id: student.id, platform: 'android', name: 'Galaxy Tab S9', enrollment_status: 'enrolled', management_status: 'online', dns_status: 'active', blocked_count: 5 }
const detail = () => ({ incident: { ...incident }, affected: [], events: [], has_more_events: false, has_more_affected: false })
const wrappers: VueWrapper[] = []
function keep<T extends VueWrapper>(wrapper: T): T { wrappers.push(wrapper); return wrapper }
const rowStubs = { RouterLink: { template: '<a href="/students/student-one"><slot /></a>' } }
const button = (wrapper: VueWrapper, text: string) => wrapper.findAll('button').find(b => b.text() === text)!
beforeEach(() => {
  Object.defineProperty(document, 'hidden', {value: false, configurable: true})
  vi.clearAllMocks()
  post.mockResolvedValue({ data: { data: {} } }); put.mockResolvedValue({ data: { data: {} } }); remove.mockResolvedValue({ data: { data: {} } })
  get.mockImplementation(async (url: string) => {
    let data: unknown = []
    if (url === '/teacher/students') data = [student]
    if (url === '/teacher/students/student-one') data = student
    if (url === '/teacher/devices') data = [device]
    if (url === '/teacher/dns-stats') data = { total: 100, blocked: 5 }
    if (url === '/teacher/dns-logs') data = { items: [] }
    if (url === '/teacher/incidents') data = { items: [{ ...incident }], has_more: false }
    if (url === '/teacher/incidents/alert-one' || url === '/teacher/system-incidents/alert-one') data = detail()
    return { data: { data } }
  })
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', ''); this.querySelector<HTMLButtonElement>('button')?.focus() }
  HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
})
afterEach(() => { for (const wrapper of wrappers.splice(0).reverse()) wrapper.unmount(); useConfirmState().value = null; document.body.innerHTML = ''; document.body.style.overflow = '' })

describe('shared workspace interactions', () => {
  it('dismisses a menu whose actions are disabled, without consuming Escape while closed', async () => {
    const wrapper = keep(mount(OverflowMenu, { attachTo: document.body, props: { label: 'Actions', items: [{ id: 'delete', label: 'Delete', disabled: true }] } }))
    const trigger = wrapper.get('button')
    const closedEscape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
    trigger.element.dispatchEvent(closedEscape)
    expect(closedEscape.defaultPrevented).toBe(false)
    await trigger.trigger('keydown', { key: 'ArrowDown' }); await flushPromises()
    await trigger.trigger('keydown', { key: 'Escape' }); await flushPromises()
    expect(document.querySelector('[role=menu]')).toBeNull()
  })
  it('keeps destructive choices hidden, navigates with arrows, and restores focus on Escape', async () => {
    const wrapper = keep(mount(OverflowMenu, { attachTo: document.body, props: { label: 'Actions for Ada', items: [{ id: 'edit', label: 'Edit' }, { id: 'delete', label: 'Delete', destructive: true }] } }))
    const trigger = wrapper.get('button')
    expect(document.querySelector('[role=menu]')).toBeNull()
    await trigger.trigger('keydown', { key: 'ArrowDown' }); await flushPromises()
    expect(trigger.attributes('aria-expanded')).toBe('true')
    expect(document.activeElement?.textContent).toBe('Edit')
    document.activeElement?.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
    expect(document.activeElement?.textContent).toBe('Delete')
    document.activeElement?.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await flushPromises()
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(trigger.element)
    expect(wrapper.emitted('select')).toBeUndefined()
  })
  it('emits only the selected overflow action and dismisses on an outside pointer', async () => {
    const wrapper = keep(mount(OverflowMenu, { attachTo: document.body, props: { label: 'Actions', items: [{ id: 'delete', label: 'Delete', destructive: true }] } }))
    await wrapper.get('button').trigger('click'); await flushPromises()
    document.querySelector<HTMLButtonElement>('[role=menuitem]')!.click(); await flushPromises()
    expect(wrapper.emitted('select')).toEqual([['delete']])
    expect(document.querySelector('[role=menu]')).toBeNull()
    await wrapper.get('button').trigger('click'); await flushPromises()
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true })); await flushPromises()
    expect(wrapper.get('button').attributes('aria-expanded')).toBe('false')
  })
  it('uses a modal dialog, handles native Escape cancellation, and returns focus', async () => {
    const host = keep(mount(defineComponent({ components: { UiDialog }, setup: () => ({ open: ref(false) }), template: '<button @click="open = true">Open</button><UiDialog v-if="open" label="Alert details" drawer @close="open = false"><button>Close</button></UiDialog>' }), { attachTo: document.body }))
    const trigger = host.get('button'); (trigger.element as HTMLButtonElement).focus(); await trigger.trigger('click')
    expect(document.querySelector('dialog')?.open).toBe(true)
    expect(document.body.style.overflow).toBe('hidden')
    document.querySelector('dialog')!.dispatchEvent(new Event('cancel', { cancelable: true })); await flushPromises()
    expect(document.querySelector('dialog')).toBeNull()
    expect(document.activeElement).toBe(trigger.element)
    expect(document.body.style.overflow).toBe('')
  })
  it('tabs support roving focus, arrows, and Home/End', async () => {
    const host = keep(mount(defineComponent({ components: { UiTabs }, setup: () => ({ tab: ref('overview'), tabs: [{ id: 'overview', label: 'Overview' }, { id: 'devices', label: 'Devices' }, { id: 'alerts', label: 'Alerts' }] }), template: '<UiTabs id="test-tabs" v-model="tab" label="Student sections" :tabs="tabs" />' }), { attachTo: document.body }))
    await host.get('[role=tab]').trigger('keydown', { key: 'ArrowRight' })
    expect(host.get('[aria-selected=true]').text()).toBe('Devices')
    expect(document.activeElement?.textContent).toBe('Devices')
    await host.get('[aria-selected=true]').trigger('keydown', { key: 'End' })
    expect(host.get('[aria-selected=true]').text()).toBe('Alerts')
    await host.get('[aria-selected=true]').trigger('keydown', { key: 'Home' })
    expect(host.get('[aria-selected=true]').text()).toBe('Overview')
    expect(host.findAll('[tabindex="0"]')).toHaveLength(1)
  })
})

describe('alert triage', () => {
  it('opens via the title button, while recovery and acknowledgement do not open the row', async () => {
    const wrapper = keep(mount(IncidentRow, { attachTo: document.body, props: { incident }, global: { plugins: [i18n()], stubs: { ...rowStubs, VpnRecoveryPanel: { template: '<button @click="$emit(\'restart\')">Restart VPN</button>' } } } }))
    await button(wrapper, 'Restart VPN').trigger('click')
    expect(wrapper.emitted('open')).toBeUndefined()
    await wrapper.get('.overflow-control button').trigger('click'); await flushPromises()
    Array.from(document.querySelectorAll<HTMLButtonElement>('[role=menuitem]')).find(b => b.textContent === 'Acknowledge')!.click(); await flushPromises()
    expect(wrapper.emitted('acknowledge')).toHaveLength(1)
    expect(wrapper.emitted('open')).toBeUndefined()
    await wrapper.get('.incident-open').trigger('click')
    expect(wrapper.emitted('open')).toHaveLength(1)
  })
  it('offers delete only once an alert is acknowledged', async () => {
    const menu = async (acknowledged: boolean) => {
      const wrapper = keep(mount(IncidentRow, { attachTo: document.body, props: { incident: { ...incident, acknowledged } }, global: { plugins: [i18n()], stubs: rowStubs } }))
      await wrapper.get('.overflow-control button').trigger('click'); await flushPromises()
      const items = Array.from(document.querySelectorAll<HTMLButtonElement>('[role=menuitem]'))
      return { wrapper, items }
    }
    const fresh = await menu(false)
    expect(fresh.items.map(b => b.textContent)).not.toContain('Delete')
    fresh.wrapper.unmount()
    const seen = await menu(true)
    expect(seen.items.map(b => b.textContent)).not.toContain('Acknowledge')
    seen.items.find(b => b.textContent === 'Delete')!.click(); await flushPromises()
    expect(seen.wrapper.emitted('delete')).toHaveLength(1)
    expect(seen.wrapper.emitted('open')).toBeUndefined()
  })
  it('opens the shared drawer directly from Overview attention without navigation', async () => {
    const wrapper = keep(mount(IncidentSummary, { attachTo: document.body, global: { plugins: [i18n()], stubs: { ...rowStubs, VpnRecoveryPanel: true } } }))
    await flushPromises(); await wrapper.get('.attention-item').trigger('click'); await flushPromises()
    expect(wrapper.findComponent(IncidentDrawer).exists()).toBe(true)
    expect(document.querySelector('dialog')?.textContent).toContain('Galaxy Tab S9')
    expect(get).toHaveBeenCalledWith('/teacher/incidents/alert-one')
    document.querySelector('dialog')!.dispatchEvent(new Event('cancel', { cancelable: true })); await flushPromises()
    expect(wrapper.findComponent(IncidentDrawer).exists()).toBe(false)
  })
  it('keeps acknowledgement and mute requests scoped to the existing endpoints', async () => {
    const wrapper = keep(mount(IncidentDrawer, { attachTo: document.body, props: { incidentId: incident.id }, global: { plugins: [i18n()], stubs: { ...rowStubs, VpnRecoveryPanel: true } } }))
    await flushPromises()
    const dialog = document.querySelector('dialog')!
    expect(dialog.querySelector('details')?.open).toBe(false)
    Array.from(dialog.querySelectorAll('button')).find(b => b.textContent === 'Acknowledge')!.click(); await flushPromises()
    expect(post).toHaveBeenCalledWith('/teacher/incidents/alert-one/acknowledge')
    expect(wrapper.emitted('updated')).toHaveLength(1)
    const select = dialog.querySelector('select')!; select.value = 'monitoring'; select.dispatchEvent(new Event('change')); await flushPromises()
    Array.from(dialog.querySelectorAll('button')).find(b => b.textContent?.trim() === en.incidents.mute)!.click(); await flushPromises()
    expect(put).toHaveBeenCalledWith('/teacher/incidents/mutes/student-one', { until_monitoring: true })
    expect(dialog.textContent).toContain(en.incidents.mute_hint)
  })
  it('uses the developer endpoint only when explicitly rendered as a system drawer', async () => {
    keep(mount(IncidentDrawer, { attachTo: document.body, props: { incidentId: incident.id, system: true }, global: { plugins: [i18n()], stubs: { ...rowStubs, VpnRecoveryPanel: true } } }))
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/teacher/system-incidents/alert-one')
    expect(document.querySelector('.alert-controls')).toBeNull()
  })
})

describe('student and policy workflows', () => {
  async function route(path: string) {
    const router = createRouter({ history: createMemoryHistory(), routes: [{path: '/activity/:section', component: {template: '<div />'}}, { path: '/students/:id', component: StudentDetailView }, { path: '/students', component: StudentsView }, { path: '/devices/:id', component: { template: '<div />' } }] })
    await router.push(path); await router.isReady(); return router
  }
  it('switches student panels through query state, preserves other query filters, and restores a direct tab link', async () => {
    const router = await route('/students/student-one?tab=devices&filter=keep')
    const wrapper = keep(mount(StudentDetailView, { attachTo: document.body, global: { plugins: [i18n(), router], stubs: { IncidentSummary: true, IssueTokenDialog: true, BrowsingActivityPanel: true, MediaActivityPanel: true } } }))
    await flushPromises()
    expect(wrapper.get('[aria-selected=true]').text()).toBe('Devices')
    expect(wrapper.find('.student-device-grid').exists()).toBe(true)
    expect(wrapper.text()).not.toContain(en.student_detail.devices.unenroll)
    await button(wrapper, 'Policies').trigger('click'); await flushPromises()
    expect(router.currentRoute.value.query).toEqual({ tab: 'policies', filter: 'keep' })
    expect(wrapper.find('.student-device-grid').exists()).toBe(false)
    expect(wrapper.text()).toContain(en.student_detail.schedules.title)
    await router.replace('/students/student-one?tab=activity'); await flushPromises()
    expect(router.currentRoute.value.path).toBe('/activity/overview')
    expect(router.currentRoute.value.query.student_id).toBe('student-one')
    await router.replace('/students/student-one?tab=invalid'); await flushPromises()
    expect(wrapper.get('[aria-selected=true]').text()).toBe('Overview')
    await vi.waitFor(() => expect(get).toHaveBeenCalledWith('/teacher/students/' + student.id, {signal: expect.any(AbortSignal)}), {timeout: 1500})
    expect(get.mock.calls.some(call => call[0] === '/teacher/dns-logs')).toBe(false)
  })
  it('requires the existing confirmation before deleting a student from overflow', async () => {
    const router = await route('/students')
    const wrapper = keep(mount(StudentsView, { attachTo: document.body, global: { plugins: [i18n(), router] } }))
    keep(mount(ConfirmModal, { attachTo: document.body }))
    await flushPromises()
    expect(wrapper.text()).not.toContain('Delete')
    await wrapper.get('.overflow-control button').trigger('click'); await flushPromises()
    document.querySelector<HTMLButtonElement>('[role=menuitem]')!.click(); await flushPromises()
    expect(remove).not.toHaveBeenCalled()
    expect(document.querySelector('dialog')?.textContent).toContain(en.students.script.confirm_delete)
    document.querySelector<HTMLButtonElement>('dialog .btn-danger')!.click(); await flushPromises()
    expect(remove).toHaveBeenCalledWith('/teacher/students/student-one')
  })
  it('keeps global binary and student inherit/on/off policy payloads intact', async () => {
    const category = { id: 'facebook', group: 'Social', global_mode: 'on', student_mode: 'inherit', effective_mode: 'on', dataset: { domain_count: 4830, version: 'test', revision: '123456789012' } }
    const base = get.getMockImplementation()!
    get.mockImplementation((url: string, ...args: unknown[]) => url.startsWith('/teacher/categories') ? Promise.resolve({ data: { data: [category] } }) : base(url, ...args))
    const wrapper = keep(mount(BlocksView, { attachTo: document.body, global: { plugins: [i18n()], stubs: { AppBlockingPanel: true } } }))
    await flushPromises()
    expect(wrapper.find('[role=switch]').exists()).toBe(true)
    expect(wrapper.find('.policy-select').exists()).toBe(false)
    await wrapper.get('[role=switch]').trigger('click'); await flushPromises()
    expect(put).toHaveBeenCalledWith('/teacher/categories/facebook', { mode: 'off' })
    await wrapper.get('.policy-scope select').setValue(student.id); await flushPromises()
    expect(wrapper.find('[role=switch]').exists()).toBe(false)
    expect(wrapper.get('.policy-select').findAll('option').map(o => o.attributes('value'))).toEqual(['inherit', 'on', 'off'])
    await wrapper.get('.policy-select').setValue('on'); await flushPromises()
    expect(put).toHaveBeenCalledWith('/teacher/categories/facebook', { mode: 'on', student_id: student.id })
  })
})
