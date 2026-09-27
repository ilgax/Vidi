import { describe, expect, it } from 'vitest'
import { readFileSync } from 'node:fs'
import {
  isAttention,
  mergeIncident,
  type Incident,
} from './incidents'
const incident = (patch: Partial<Incident> = {}): Incident => ({
  id: 'one',
  type: 'vpn_offline',
  audience: 'teacher',
  component: 'device',
  severity: 'critical',
  state: 'active',
  student_id: 'student',
  device_id: 'device',
  student_name: 'Student',
  device_name: 'Tablet',
  first_seen_at: '2026-09-08T10:00:00Z',
  last_seen_at: '2026-09-08T10:01:00Z',
  resolved_at: null,
  healthy_since: null,
  acknowledged: false,
  requires_attention: true,
  suppressed: false,
  suppression_reason: '',
  occurrence_count: 1,
  recovery_count: 0,
  affected_count: 0,
  impacted: true,
  root_id: null,
  version: 1,
  ...patch,
})
describe('Alerts v2 presentation policy', () => {
  it.each([
    { severity: 'info' },
    { state: 'resolved' },
    { suppressed: true },
    { root_id: 'root' },
    { severity: 'warning', requires_attention: false },
  ] as Partial<Incident>[])('excludes non-actionable activity %j', (patch) => {
    expect(isAttention(incident(patch))).toBe(false)
  })
  it('admits configurable actionable warnings', () =>
    expect(
      isAttention(incident({ severity: 'warning', requires_attention: true })),
    ).toBe(true))
  it('does not overwrite a newer incident with a delayed realtime response', () => {
    const newest = incident({ version: 4 })
    expect(
      mergeIncident([newest], incident({ version: 3, state: 'detected' })),
    ).toEqual([newest])
  })
  it('updates only the affected record and preserves others', () => {
    const other = incident({ id: 'other' })
    expect(
      mergeIncident(
        [incident(), other],
        incident({ version: 2, acknowledged: true }),
      ),
    ).toEqual([incident({ version: 2, acknowledged: true }), other])
  })
})
describe('Alerts v2 dashboard integration', () => {
  const source = readFileSync(
    new URL('./views/IncidentsView.vue', import.meta.url),
    'utf8',
  )
  const router = readFileSync(new URL('./router.ts', import.meta.url), 'utf8')
  const drawer = readFileSync(new URL('./components/IncidentDrawer.vue', import.meta.url), 'utf8')
  it('has teacher tabs and a guarded dedicated system route', () => {
    expect(source).toContain('incidents.attention')
    expect(source).toContain('incidents.activity')
    expect(router).toContain("path: '/system-alerts'")
    expect(router).toMatch(/path: '\/system-alerts'.*requiresRole: 'dev'/)
  })
  it('requests bounded server pages and never resolves the condition from the UI', () => {
    expect(source).toMatch(/limit:\s*50/)
    expect(source).toMatch(/offset:\s*offset.value/)
    expect(source).toContain('/acknowledge')
    expect(source).not.toContain('resolved_at: new Date')
    expect(drawer).toContain('has_more_events')
    expect(drawer).not.toContain('resolved_at: new Date')
  })
  it('includes correlation, recoveries and scoped diagnostics', () => {
    expect(drawer).toContain('detail.affected')
    expect(drawer).toContain('detail.events')
    expect(drawer).toContain('<details v-if="system">')
    expect(source).toContain('incident_updated')
    expect(source).toContain('mergeIncident')
  })
  it('states mute restrictions and exposes safe presets', () => {
    expect(drawer).toContain('incidents.mute_hint')
    for (const v of ['30', '60', '120', 'monitoring', 'custom'])
      expect(drawer).toContain(`value="${v}"`)
  })
  it('keeps runner diagnostics in the system view and translates operational evidence', () => {
    expect(drawer).toContain(`v-if="system && detail.incident.type === 'runner_disk_pressure'"`)
    expect(drawer).toContain(`v-if="system && detail.incident.type === 'runner_maintenance_missing'"`)
    const evidence = readFileSync(new URL('./components/RunnerDiskEvidence.vue', import.meta.url), 'utf8')
    for (const field of ['host_mode', 'runner_toolcache_bytes', 'runner_update_bytes', 'docker_total_bytes', 'docker_reclaimable_bytes', 'journal_bytes', 'cleanup_reclaimed_bytes']) {
      expect(evidence).toContain(field)
    }
    expect(evidence).toContain("t('incidents.runner_disk.unavailable')")
    for (const locale of ['en', 'tr']) {
      const messages = JSON.parse(readFileSync(new URL(`./i18n/locales/${locale}.json`, import.meta.url), 'utf8'))
      expect(messages.incidents.types.runner_disk_pressure.dev_title).toBeTruthy()
      expect(messages.incidents.types.runner_maintenance_missing.dev_title).toBeTruthy()
      expect(messages.incidents.runner_missing.explanation).toBeTruthy()
      for (const key of ['host', 'mode', 'dedicated', 'shared', 'toolcache', 'update', 'docker', 'reclaimable', 'journal', 'cleanup_level', 'reclaimed', 'unavailable']) {
        expect(messages.incidents.runner_disk[key]).toBeTruthy()
      }
      for (const key of ['warning', 'critical', 'watch', 'resolved', 'workspace', 'succeeded', 'failed', 'job_active', 'guard_unavailable']) {
        expect(messages.incidents.runner_disk[key]).toBeTruthy()
      }
    }
  })
})
