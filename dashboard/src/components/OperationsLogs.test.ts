// @vitest-environment jsdom
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {mount, type VueWrapper} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import OperationsLogs from './OperationsLogs.vue'
import type {Operation, OperationsHost} from '../operations'
import {exportLogCapture, type LogCapture} from '../operationsLogs'

const host: OperationsHost = {id: 'host', name: 'Production', role: 'production', online: true, active: true, last_seen: 1000, revision: '1', capabilities: ['search_logs'], observation: {executor_version: '1', observed_at: 1000, disk: {total: 100, free: 50, used: 50}}}
const wrappers: VueWrapper[] = []
function render(locale = 'en') {
  const wrapper = mount(OperationsLogs, {props: {host, canSearch: true}, global: {plugins: [createI18n({legacy: false, locale, messages: {en: {}, tr: {}}})]}})
  wrappers.push(wrapper); return wrapper
}
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(new Date('2026-09-12T12:00:00Z')) })
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.restoreAllMocks(); vi.useRealTimers() })
function receipt(wrapper: VueWrapper, count = 121): Operation {
  const args = wrapper.emitted('request')!.at(-1)![1] as Record<string, unknown>
  const data: LogCapture = {format: 1, source: String(args.service), since: Number(args.since), until: Number(args.until), observed_at: Number(args.until), severity: 'all', request_id: '', limit: 500, scanned: count, truncated: false, entries: Array.from({length: count}, (_, i) => ({timestamp: null, severity: 'info', request_id: null, message: `Line ${i}`}))}
  return {id: 'operation', host: 'host', action: 'search_logs', status: 'succeeded', created: Number(args.until), arguments: args, result: {data}}
}

describe('Operations log search', () => {
  it('sends time and exact request filters through the existing operation request path', async () => {
    const wrapper = render()
    await wrapper.get('[aria-label="Severity"]').setValue('error')
    await wrapper.get('[aria-label="Request ID"]').setValue('request-123')
    await wrapper.get('form').trigger('submit')
    const [action, args] = wrapper.emitted('request')![0] as [string, Record<string, unknown>]
    expect(action).toBe('search_logs'); expect(args).toMatchObject({service: 'admin', severity: 'error', request_id: 'request-123'})
    expect(Number(args.until) - Number(args.since)).toBe(1800)
    await wrapper.get('[aria-label="To"]').setValue('2026-09-10T00:00:00')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('request')).toHaveLength(1)
    expect(wrapper.get('[role="alert"]').text()).toContain('valid range')
  })
  it('paginates a fixed capture and hides results after filters or host change', async () => {
    const wrapper = render(); await wrapper.get('form').trigger('submit')
    const operation = receipt(wrapper); await wrapper.setProps({operation})
    expect(wrapper.findAll('li')).toHaveLength(50); expect(wrapper.findAll('li')[0]!.text()).toContain('Line 120')
    await wrapper.findAll('button').find(button => button.text() === 'Older')!.trigger('click')
    expect(wrapper.findAll('li')[0]!.text()).toContain('Line 70')
    await wrapper.get('[aria-label="Source"]').setValue('core')
    expect(wrapper.findAll('li')).toHaveLength(0)
    expect(wrapper.findAll('button').find(button => button.text() === 'Export redacted logs')!.attributes('disabled')).toBeDefined()
    await wrapper.setProps({host: {...host, id: 'other'}})
    expect(wrapper.findAll('li')).toHaveLength(0)
  })
  it('distinguishes capture failure, truncation and no matches', async () => {
    const wrapper = render(); await wrapper.get('form').trigger('submit')
    const operation = receipt(wrapper, 0); await wrapper.setProps({operation: {...operation, status: 'failed', result: {}}})
    expect(wrapper.text()).toContain('Log capture did not complete')
    expect(wrapper.text()).not.toContain('No matching lines')
    await wrapper.setProps({operation: {...operation, result: {data: {...operation.result.data, truncated: true}}}})
    expect(wrapper.text()).toContain('Narrow the time range'); expect(wrapper.text()).toContain('No matching lines in this bounded capture')
  })
  it('bounds live tail, skips busy or hidden pages, and stops after ten minutes', async () => {
    const wrapper = render(); vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    await wrapper.findAll('button').find(button => button.text() === 'Start live tail')!.trigger('click')
    expect(wrapper.emitted('request')).toHaveLength(1)
    await wrapper.setProps({canSearch: false}); await vi.advanceTimersByTimeAsync(30000)
    expect(wrapper.emitted('request')).toHaveLength(1)
    await wrapper.setProps({canSearch: true}); await vi.advanceTimersByTimeAsync(30000)
    expect(wrapper.emitted('request')).toHaveLength(2)
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden'); await vi.advanceTimersByTimeAsync(600000)
    expect(wrapper.emitted('request')).toHaveLength(2)
    expect(wrapper.text()).toContain('Start live tail')
  })
  it('shows Turkish controls and exports only the captured redacted text', async () => {
    const wrapper = render('tr'); await wrapper.get('form').trigger('submit')
    const operation = receipt(wrapper, 1); operation.result.data.entries[0].message = '[redacted credential-bearing line]'
    await wrapper.setProps({operation})
    expect(wrapper.text()).toContain('Günlük arama'); expect(wrapper.text()).toContain('Gizlenmiş günlükleri indir')
    expect(exportLogCapture(operation.result.data)).toContain('[redacted credential-bearing line]')
  })
})
