import {describe, expect, it} from 'vitest'
import {summarizeStudentScreenTime, type StudentScreenTimeSnapshot} from './studentScreenTime'

const now = Date.parse('2026-09-10T12:00:00Z')
function report(studentId: string, minutes: number, overrides: Partial<StudentScreenTimeSnapshot> = {}) {
  return {studentId, snapshot: {captured_at: '2026-09-10T11:00:00Z', device_timezone: 'Europe/Istanbul', total_foreground_ms: minutes * 60_000, entries: [{package_name: 'unlisted.app', app_category: 7, foreground_ms: minutes * 60_000}], ...overrides}}
}
describe('student screen-time averages', () => {
  it('sums devices per student and counts students, including reported zero usage', () => {
    const result = summarizeStudentScreenTime([report('a', 60), report('a', 30), report('b', 30), report('c', 0)], 'Europe/Istanbul', now)
    expect(result.studentCount).toBe(3)
    expect(result.averageMs).toBe(40 * 60_000)
    expect(result.categories[0]?.share).toBe(1)
  })
  it('excludes old, future and invalid snapshots using the school day regardless of device timezone', () => {
    const result = summarizeStudentScreenTime([
      report('a', 60, {captured_at: '2026-09-09T22:00:00Z'}),
      report('b', 60, {captured_at: '2026-09-09T20:00:00Z'}),
      report('c', 60, {captured_at: '2026-09-10T13:00:00Z'}),
      report('d', 60, {device_timezone: 'invalid'}),
      report('e', 60, {device_timezone: undefined}),
      report('f', 60, {total_foreground_ms: NaN}),
    ], 'Europe/Istanbul', now)
    expect(result.studentCount).toBe(3)
  })
  it('keeps unknown apps and unlisted usage in Other without exceeding reported totals', () => {
    const result = summarizeStudentScreenTime([report('a', 60, {entries: [
      {package_name: 'unlisted.app', app_category: 7, foreground_ms: 20 * 60_000},
      {package_name: 'unknown.app', foreground_ms: 10 * 60_000},
      {package_name: 'com.whatsapp', foreground_ms: -1},
    ]})], 'Europe/Istanbul', now)
    expect(result.categories[0]?.averageMs).toBe(20 * 60_000)
    expect(result.categories.find(category => category.id === 'other')?.averageMs).toBe(40 * 60_000)
    const excess = summarizeStudentScreenTime([report('a', 60, {entries: [{package_name: 'com.whatsapp', foreground_ms: 100 * 60_000}]})], 'Europe/Istanbul', now)
    expect(excess.categories.reduce((sum, category) => sum + category.averageMs, 0)).toBe(60 * 60_000)
  })
  it('uses Android categories for arbitrary packages and groups missing or unknown metadata into Other', () => {
    const result = summarizeStudentScreenTime([report('a', 60, {entries: [
      {package_name: 'new.app', app_category: 0, foreground_ms: 10 * 60_000},
      {package_name: 'com.google.android.youtube', foreground_ms: 10 * 60_000},
      {package_name: 'unknown.category', app_category: 99, foreground_ms: 10 * 60_000},
      {package_name: 'undefined.category', app_category: -1, foreground_ms: 10 * 60_000},
      {package_name: 'null.category', app_category: null, foreground_ms: 10 * 60_000},
    ]})], 'Europe/Istanbul', now)
    expect(result.categories.map(category => category.id)).toEqual(['games', 'other'])
    expect(result.categories[1]?.averageMs).toBe(50 * 60_000)
  })
  it('uses calendar windows and averages observed days per student without inventing zeros', () => {
    const reports = [report('a', 60), report('a', 180, {captured_at: '2026-09-09T12:00:00Z'}), report('b', 30), report('a', 600, {captured_at: '2026-09-03T12:00:00Z'})]
    expect(summarizeStudentScreenTime(reports, 'Europe/Istanbul', now, 'today').averageMs).toBe(45 * 60_000)
    expect(summarizeStudentScreenTime(reports, 'Europe/Istanbul', now, '7d').averageMs).toBe(75 * 60_000)
    expect(summarizeStudentScreenTime(reports, 'Europe/Istanbul', now, '30d').averageMs).toBe(155 * 60_000)
  })
  it('excludes missing totals from the denominator but includes a real zero report', () => {
    const reports = [report('reported', 60), report('zero', 0),
      report('missing', 0, {total_foreground_ms: undefined as unknown as number}),
      report('null', 0, {total_foreground_ms: null as unknown as number})]
    expect(summarizeStudentScreenTime(reports, 'Europe/Istanbul', now)).toMatchObject({studentCount: 2, averageMs: 30 * 60_000})
  })
  it('returns an empty summary when nobody reports', () => {
    expect(summarizeStudentScreenTime([], 'Europe/Istanbul', now)).toMatchObject({studentCount: 0, averageMs: 0})
  })
})
