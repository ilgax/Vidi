// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { defineComponent } from 'vue'
import en from './i18n/locales/en.json'
import TeachersView from './views/TeachersView.vue'
import ImpersonateView from './views/ImpersonateView.vue'
import ConfirmModal from './components/ConfirmModal.vue'
import OverflowMenu from './components/OverflowMenu.vue'
import { useConfirmState } from './composables/useConfirm'

const { get, put, remove, impersonate } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), remove: vi.fn(), impersonate: vi.fn() }))
vi.mock('./api', () => ({ default: { get, put, delete: remove } }))
vi.mock('./stores/auth', () => ({ useAuthStore: () => ({ effectiveRole: 'dev', startImpersonating: impersonate }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
const teacher = (active = false, count = 0) => ({ id: 'teacher-one', name: 'Ada', surname: 'Yılmaz', role: 'teacher', is_active: active, student_count: count, can_purge: !active, created_at: new Date().toISOString() })
const wrappers: VueWrapper[] = []
function render(view: any) {
  const root = defineComponent({ components: { View: view, ConfirmModal }, template: '<View/><ConfirmModal/>' })
  const wrapper = mount(root, { attachTo: document.body, global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })] } })
  wrappers.push(wrapper)
  return wrapper
}
function click(text: string) {
  const button = [...document.querySelectorAll('button')].find(b => b.textContent?.trim() === text)
  expect(button, text).toBeTruthy()
  button!.click()
  return flushPromises()
}
async function openPurge(wrapper: VueWrapper) {
  wrapper.findComponent(OverflowMenu).vm.$emit('select', 'delete')
  await flushPromises()
}
beforeEach(() => {
  vi.resetAllMocks()
  get.mockResolvedValue({ data: { data: [teacher()] } })
  put.mockResolvedValue({ data: { data: {} } })
  remove.mockResolvedValue({ data: { data: {} } })
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
})
afterEach(() => {
  wrappers.splice(0).reverse().forEach(w => w.unmount())
  useConfirmState().value = null
  document.body.innerHTML = ''
})

describe('teacher lifecycle', () => {
  it('offers Disable for active teachers and Enable plus purge for disabled teachers', async () => {
    get.mockResolvedValueOnce({ data: { data: [teacher(true)] } })
    const wrapper = render(TeachersView)
    await flushPromises()
    expect(wrapper.findComponent(OverflowMenu).props('items').map((i: any) => i.label)).toEqual(['Disable'])
    wrapper.findComponent(OverflowMenu).vm.$emit('select', 'toggle')
    await flushPromises()
    await click('OK')
    expect(put).toHaveBeenCalledWith('/dev/teachers/teacher-one', { is_active: false })
    expect(wrapper.findComponent(OverflowMenu).props('items').map((i: any) => i.label)).toEqual(['Enable', 'Delete permanently'])
    wrapper.findComponent(OverflowMenu).vm.$emit('select', 'toggle')
    await flushPromises()
    await click('OK')
    expect(put).toHaveBeenLastCalledWith('/dev/teachers/teacher-one', { is_active: true })
  })

  it('waits for success, blocks duplicate submissions and uses the distinct purge endpoint', async () => {
    let finish!: (value: unknown) => void
    remove.mockReturnValue(new Promise(resolve => { finish = resolve }))
    const wrapper = render(TeachersView)
    await flushPromises()
    await openPurge(wrapper)
    expect(document.body.textContent).toContain('owns 0 students')
    await click('Delete permanently')
    expect(remove).toHaveBeenCalledWith('/dev/teachers/teacher-one/purge', { params: { cascade_students: false } })
    expect(wrapper.text()).toContain('Ada Yılmaz')
    await openPurge(wrapper)
    expect(remove).toHaveBeenCalledTimes(1)
    expect(wrapper.findComponent(OverflowMenu).props('items').every((i: any) => i.disabled)).toBe(true)
    finish({ data: { data: {} } }); await flushPromises()
    expect(wrapper.text()).not.toContain('Ada Yılmaz')
  })

  it('requires a second dialog and exact typed name before cascading', async () => {
    get.mockResolvedValue({ data: { data: [teacher(false, 2)] } })
    const wrapper = render(TeachersView)
    await flushPromises(); await openPurge(wrapper)
    await click('Continue to permanent deletion')
    const confirm = () => document.querySelector<HTMLButtonElement>('dialog .btn-danger')!
    expect(confirm().disabled).toBe(true)
    await new DOMWrapper(document.querySelector('dialog input')!).setValue('Ada')
    expect(confirm().disabled).toBe(true)
    expect(remove).not.toHaveBeenCalled()
    await new DOMWrapper(document.querySelector('dialog input')!).setValue('Ada Yılmaz')
    expect(confirm().disabled).toBe(false)
    await click('Delete teacher and 2 students permanently')
    expect(remove).toHaveBeenCalledWith('/dev/teachers/teacher-one/purge', { params: { cascade_students: true } })
  })

  it('handles a 409 ownership change with fresh consent and leaves the row on cancellation', async () => {
    remove.mockRejectedValueOnce({ response: { status: 409, data: { detail: { code: 'teacher_owns_students', student_count: 3 } } } })
    const wrapper = render(TeachersView)
    await flushPromises(); await openPurge(wrapper); await click('Delete permanently')
    expect(document.body.textContent).toContain('owns 3 students')
    expect(remove).toHaveBeenCalledTimes(1)
    await click('Cancel')
    expect(wrapper.text()).toContain('Ada Yılmaz')
    expect(remove).toHaveBeenCalledTimes(1)
  })

  it('keeps the row when the backend refuses purge', async () => {
    remove.mockRejectedValue({ response: { status: 503 } })
    const wrapper = render(TeachersView)
    await flushPromises(); await openPurge(wrapper); await click('Delete permanently')
    expect(wrapper.text()).toContain('Ada Yılmaz')
    expect(wrapper.findComponent(OverflowMenu).props('items').every((i: any) => !i.disabled)).toBe(true)
  })

  it('shows purge for legacy disabled teachers and impersonation only for active teachers', async () => {
    get.mockResolvedValue({ data: { data: [teacher(), { ...teacher(true), id: 'active', name: 'Active' }, { ...teacher(), id: 'other', name: 'Other dev', can_purge: false }] } })
    const wrapper = render(ImpersonateView)
    await flushPromises()
    const rows = wrapper.findAll('tr')
    expect(rows[0]!.text()).toContain('Delete permanently')
    expect(rows[0]!.text()).not.toContain('Impersonate')
    expect(rows[2]!.find('button').exists()).toBe(false)
    await rows[1]!.get('button').trigger('click')
    expect(impersonate).toHaveBeenCalledWith(expect.objectContaining({ id: 'active' }))
    await rows[0]!.get('button').trigger('click'); await flushPromises()
    await click('Delete permanently')
    expect(remove).toHaveBeenCalledWith('/dev/teachers/teacher-one/purge', { params: { cascade_students: false } })
    expect(wrapper.text()).not.toContain('Ada Yılmaz')
  })
})
