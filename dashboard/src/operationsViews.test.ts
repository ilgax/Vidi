// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import BackupVerification from './components/BackupVerification.vue'
import StudentTransfer from './components/StudentTransfer.vue'
import ReleaseHistory from './components/ReleaseHistory.vue'
import type {ReleaseAttempt} from './operations'
import type { VerificationReceipt } from './operations'

const { get, post } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('./api', () => ({ default: { get, post } }))
const wrappers: VueWrapper[] = []
const i18n = () => createI18n({ legacy: false, locale: 'en', messages: { en: {} } })
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.clearAllMocks() })

describe('Backup restore evidence', () => {
  const success: VerificationReceipt = { status: 'succeeded', stage: 'complete', started_at: 100, completed_at: 200, exit_code: 0, report: { snapshot_key: 'rolling/2026/09/exact-snapshot', snapshot_created_at: '2026-09-11T00:00:00Z', release: 'v1.4.2', schema: { alembic: 'revision', nanomdm: '1' }, database_checks: 'passed' } }
  it('shows a failed current attempt separately from the exact last successful restore', async () => {
    const wrapper = mount(BackupVerification, { props: { now: 300, verification: { available: true, latest: { ...success, status: 'failed', stage: 'pull', exit_code: 1, report: null }, last_success: success } }, global: { plugins: [i18n()] } })
    wrappers.push(wrapper)
    expect(wrapper.text()).toContain('Latest attempt: Failed')
    expect(wrapper.text()).toContain('rolling/2026/09/exact-snapshot')
    await wrapper.setProps({ now: 9 * 86400 })
    expect(wrapper.text()).toContain('Successful verification is overdue')
  })
  it('keeps missing evidence unavailable and interrupted attempts uncertain', async () => {
    const wrapper = mount(BackupVerification, { props: { now: 20000, verification: { available: false } }, global: { plugins: [i18n()] } })
    wrappers.push(wrapper)
    expect(wrapper.text()).toContain('Verification receipt unavailable')
    expect(wrapper.text()).toContain('No successful isolated restore evidence yet')
    await wrapper.setProps({ verification: { available: true, latest: { ...success, status: 'running', started_at: 1, completed_at: null, report: null } } })
    expect(wrapper.text()).toContain('outcome unknown')
  })
})

describe('Host release recovery evidence', () => {
  const success: ReleaseAttempt = {release: 'v1.4.2', bundle: 'a'.repeat(64), status: 'succeeded', kind: 'deploy', started_at: 100, finished_at: 150, exit_code: 0}
  it('keeps the interrupted target and last success separate without presenting a previous bundle as safe rollback', () => {
    const pending: ReleaseAttempt = {...success, release: 'v1.4.3', status: 'deploying', started_at: 200, finished_at: undefined, exit_code: undefined}
    const wrapper = mount(ReleaseHistory, {props: {releases: {available: true, state: 'interrupted', current: {identity: 'b'.repeat(64), release: 'v1.4.3'}, previous: {identity: 'a'.repeat(64), release: 'v1.4.2'}, latest: pending, last_success: success, history: [pending, success]}}, global: {plugins: [i18n()]}})
    wrappers.push(wrapper)
    expect(wrapper.text()).toContain('Deployment interrupted; outcome unknown.')
    expect(wrapper.text()).toContain('Last successful deployment: v1.4.2')
    expect(wrapper.text()).toContain('Recovery target: v1.4.3')
    expect(wrapper.text()).toContain('not proof that its schema is safe to restore')
  })
  it('does not invent release success or a recovery target when the deployment lock is busy or observations are missing', async () => {
    const wrapper = mount(ReleaseHistory, {global: {plugins: [i18n()]}})
    wrappers.push(wrapper)
    expect(wrapper.text()).toContain('Release receipts unavailable.')
    expect(wrapper.text()).toContain('No successful deployment receipt available.')
    await wrapper.setProps({releases: {available: true, state: 'running'}})
    expect(wrapper.text()).toContain('Deployment is running.')
    expect(wrapper.text()).not.toContain('Recovery target:')
  })
})

it('retries a student transfer with its exact reviewed destination, group and idempotency key', async () => {
  const options = { source: { id: 'source', name: 'Source', role: 'teacher' }, teachers: [{ id: 'target', name: 'Target' }], groups: [{ id: 'group', name: 'Class', teacher_id: 'target' }], preview: { revision: 'a'.repeat(64), devices: [], policies: [] } }
  get.mockImplementation(async () => ({ data: { data: structuredClone(options) } }))
  post.mockRejectedValueOnce(new Error('response lost')).mockResolvedValueOnce({ data: {} })
  const wrapper = mount(StudentTransfer, { props: { studentId: 'student', studentName: 'Ada' }, global: { plugins: [i18n()], stubs: { UiDialog: { template: '<div role="dialog"><slot /></div>' } } } })
  wrappers.push(wrapper)
  await flushPromises()
  await wrapper.get('button').trigger('click')
  await flushPromises()
  await wrapper.get('select').setValue('target')
  await flushPromises()
  await wrapper.findAll('select')[1]!.setValue('group')
  await wrapper.get('input[type=checkbox]').setValue(true)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(post).toHaveBeenCalledTimes(1)
  expect(wrapper.findAll('select').every(select => select.attributes('disabled') !== undefined)).toBe(true)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(post).toHaveBeenCalledTimes(2)
  expect(post.mock.calls[0]![1]).toEqual(post.mock.calls[1]![1])
  expect(post.mock.calls[0]![1]).toMatchObject({ destination_id: 'target', group_id: 'group' })
  expect(wrapper.emitted('transferred')).toHaveLength(1)
})
