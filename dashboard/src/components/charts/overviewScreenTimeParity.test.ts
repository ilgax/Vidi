import {describe, expect, it} from 'vitest'
import {readFileSync} from 'node:fs'
import {summarizeStudentScreenTime, type StudentScreenTimeSnapshot} from './studentScreenTime'
import type {DnsWindow} from './types'

// The same JSON fixture is consumed by
// services/core/internal/api/overview_screen_time_test.go. Expected values are
// generated from this TypeScript reference; the Go aggregator is pinned to it.
interface FixtureCase {
  name: string
  timezone: string
  now: string
  window: DnsWindow
  scope: {total_students: number; eligible_devices: number; pending_requests: number}
  reports: {student_id: string; device_id: string; snapshot: StudentScreenTimeSnapshot}[]
  expected: {
    coverage: {reporting_students: number; total_students: number; eligible_devices: number}
    average_ms: number
    categories: {id: string; average_ms: number; share: number}[]
  }
}

const fixture = JSON.parse(readFileSync(
  new URL('../../../../services/core/internal/api/testdata/overview_screen_time_parity.json', import.meta.url),
  'utf8',
)) as {cases: FixtureCase[]}

describe('overview screen-time shared parity fixture', () => {
  it('contains deterministic coverage of categories, days, devices and malformed values', () => {
    expect(fixture.cases.map(testCase => testCase.name)).toEqual([
      'istanbul_mixed_devices_days_and_categories',
      'istanbul_production_representable',
      'new_york_dst_window',
      'today_calendar_and_missing_day_start',
      'no_valid_observations',
    ])
  })

  for (const testCase of fixture.cases) {
    it(`matches the reference summary for ${testCase.name}`, () => {
      const result = summarizeStudentScreenTime(
        testCase.reports.map(report => ({studentId: report.student_id, snapshot: report.snapshot})),
        testCase.timezone,
        Date.parse(testCase.now),
        testCase.window,
      )
      expect(result.studentCount).toBe(testCase.expected.coverage.reporting_students)
      expect(result.averageMs).toBeCloseTo(testCase.expected.average_ms, 6)
      expect(result.categories.map(category => category.id)).toEqual(
        testCase.expected.categories.map(category => category.id),
      )
      for (const [index, expected] of testCase.expected.categories.entries()) {
        expect(result.categories[index]!.averageMs).toBeCloseTo(expected.average_ms, 6)
        expect(result.categories[index]!.share).toBeCloseTo(expected.share, 12)
      }
    })
  }
})
