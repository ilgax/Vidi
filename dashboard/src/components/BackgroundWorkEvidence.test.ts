// @vitest-environment jsdom
import {expect, it} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import BackgroundWorkEvidence from './BackgroundWorkEvidence.vue'
import type {Incident} from '../incidents'
const incident: Incident = {
  id: 'job', type: 'job_backlog', audience: 'dev', component: 'core', severity: 'warning', state: 'active',
  student_id: null, device_id: null, student_name: '', device_name: '', first_seen_at: '2026-09-12T19:00:00Z', last_seen_at: '2026-09-12T19:00:00Z',
  resolved_at: null, healthy_since: null, acknowledged: false, requires_attention: true, suppressed: false, suppression_reason: '',
  occurrence_count: 1, recovery_count: 0, affected_count: 0, impacted: false, root_id: null, version: 1,
  details: {queue: 'incident_push', overdue_count: 3, oldest_age_seconds: 420, observed_at: '2026-09-12T19:00:00Z', clock_evidence_unavailable: false},
}
it('explains the processing delay without treating a healthy queue as device delivery', async () => {
  const wrapper = mount(BackgroundWorkEvidence, {props: {incident}, global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]}})
  expect(wrapper.text()).toContain('scheduled next attempt')
  expect(wrapper.text()).toContain('7 min')
  expect(wrapper.text()).toContain('does not prove notification delivery')
  await wrapper.setProps({incident: {...incident, state: 'resolved', details: {...incident.details, overdue_count: 0, oldest_age_seconds: 0}}})
  expect(wrapper.text()).toContain('observed healthy for five minutes')
  wrapper.unmount()
})
it('keeps invalid clock evidence unavailable and renders Turkish worker guidance', () => {
  const wrapper = mount(BackgroundWorkEvidence, {props: {incident: {...incident, type: 'recovery_worker_failure', suppression_reason: 'evidence_unavailable', details: {...incident.details, queue: 'repair_expiry', clock_evidence_unavailable: true}}}, global: {plugins: [createI18n({legacy: false, locale: 'tr', messages: {tr: {}}})]}})
  expect(wrapper.text()).toContain('Önceki sorun çözülmüş sayılmadı')
  expect(wrapper.findAll('dd')[0]!.text()).toBe('—')
  expect(wrapper.text()).toContain('Core servisinin günlüklerini')
  wrapper.unmount()
})
