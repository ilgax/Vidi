// @vitest-environment jsdom
import {expect, it} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import OperationsHealthEvidence from './OperationsHealthEvidence.vue'
import type {Incident} from '../incidents'
const incident: Incident = {
  id: 'host', type: 'host_capacity_pressure', audience: 'dev', component: 'operations', severity: 'warning', state: 'active',
  student_id: null, device_id: null, student_name: '', device_name: '', first_seen_at: '2026-09-12T19:00:00Z', last_seen_at: '2026-09-12T19:00:00Z',
  resolved_at: null, healthy_since: null, acknowledged: false, requires_attention: true, suppressed: false, suppression_reason: '',
  occurrence_count: 1, recovery_count: 0, affected_count: 0, impacted: false, root_id: null, version: 1,
  details: {host_id: 'fixture', host_role: 'production', signal: 'memory', percent: 95, observed_at: '2026-09-12T19:00:00Z', status: 'failure'},
}
it('links to Operations and replaces stale usage with unavailable evidence', async () => {
  const wrapper = mount(OperationsHealthEvidence, {props: {incident}, global: {stubs: {RouterLink: true}, plugins: [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]}})
  expect(wrapper.text()).toContain('95.0%')
  expect(wrapper.text()).toContain('does not prove student impact')
  expect(wrapper.find('router-link-stub').attributes('to')).toBe('/operations')
  await wrapper.setProps({incident: {...incident, suppression_reason: 'evidence_unavailable', details: {...incident.details, status: 'unavailable'}}})
  expect(wrapper.text()).not.toContain('95.0%')
  expect(wrapper.text()).toContain('has not been marked recovered')
  wrapper.unmount()
})
it('distinguishes retired host monitoring from healthy recovery in Turkish', () => {
  const wrapper = mount(OperationsHealthEvidence, {props: {incident: {...incident, state: 'resolved', details: {...incident.details, monitoring_ended: true, host_role: 'verifier'}}}, global: {stubs: {RouterLink: true}, plugins: [createI18n({legacy: false, locale: 'tr', messages: {tr: {}}})]}})
  expect(wrapper.text()).toContain('Bu, sağlıklı olduğu anlamına gelmez')
  expect(wrapper.text()).toContain('Doğrulayıcı')
  expect(wrapper.text()).not.toContain('Beş dakika boyunca')
  wrapper.unmount()
})
