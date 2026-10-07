import {describe, expect, it} from 'vitest'
import {nextSchoolMidnight, normalizeOverviewScreenTime, overviewScreenTimeCategories, schoolLocalDay} from './overviewScreenTime'

function validResponse(overrides: Record<string, unknown> = {}) {
  return {
    window: 'today',
    timezone: 'Europe/Istanbul',
    generated_at: '2026-09-10T12:00:00Z',
    average_ms: 3_600_000,
    coverage: {reporting_students: 2, total_students: 3, eligible_devices: 2},
    categories: [{id: 'social', average_ms: 3_600_000, share: 1}],
    pending_requests: 0,
    ...overrides,
  }
}

describe('overview aggregate response validation', () => {
  it('accepts a complete response and ignores unrelated extra fields', () => {
    const normalized = normalizeOverviewScreenTime(validResponse({server_note: 'extra', nested: {a: 1}}), 'today')
    expect(normalized).toMatchObject({
      window: 'today', timezone: 'Europe/Istanbul', average_ms: 3_600_000, pending_requests: 0,
    })
    expect(normalized?.categories).toEqual([{id: 'social', average_ms: 3_600_000, share: 1}])
  })

  it('accepts a structurally valid all-zero result as a real empty result', () => {
    const normalized = normalizeOverviewScreenTime(validResponse({
      average_ms: 0,
      coverage: {reporting_students: 0, total_students: 0, eligible_devices: 0},
      categories: [],
      pending_requests: 0,
    }), 'today')
    expect(normalized).not.toBeNull()
    expect(normalized?.coverage.reporting_students).toBe(0)
    expect(normalized?.categories).toEqual([])
  })

  it('rejects non-object, array, and primitive payloads', () => {
    for (const payload of [null, undefined, [], [validResponse()], 'summary', 42, true]) {
      expect(normalizeOverviewScreenTime(payload, 'today')).toBeNull()
    }
  })

  it('rejects a response missing any required field', () => {
    for (const field of ['window', 'timezone', 'generated_at', 'average_ms', 'coverage', 'categories', 'pending_requests']) {
      const response = validResponse()
      delete (response as Record<string, unknown>)[field]
      expect(normalizeOverviewScreenTime(response, 'today'), field).toBeNull()
    }
  })

  it('rejects a response missing coverage fields or pending count', () => {
    for (const field of ['reporting_students', 'total_students', 'eligible_devices']) {
      const coverage = {reporting_students: 2, total_students: 3, eligible_devices: 2}
      delete (coverage as Record<string, unknown>)[field]
      expect(normalizeOverviewScreenTime(validResponse({coverage}), 'today'), field).toBeNull()
    }
    expect(normalizeOverviewScreenTime(validResponse({coverage: {}}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({coverage: []}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({coverage: 'students'}), 'today')).toBeNull()
  })

  it('rejects a mismatched or unsupported window', () => {
    expect(normalizeOverviewScreenTime(validResponse(), '7d')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({window: 'all'}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({window: 7}), 'today')).toBeNull()
  })

  it('rejects invalid timezones and unparseable generation timestamps', () => {
    expect(normalizeOverviewScreenTime(validResponse({timezone: ''}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({timezone: 'Not/AZone'}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({timezone: 3}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({generated_at: ''}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({generated_at: 'not-a-date'}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({generated_at: 123}), 'today')).toBeNull()
  })

  it('rejects malformed numeric values instead of defaulting them to zero', () => {
    expect(normalizeOverviewScreenTime(validResponse({average_ms: -1}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({average_ms: '3600000'}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({average_ms: Number.NaN}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({average_ms: Number.POSITIVE_INFINITY}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({pending_requests: -1}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({pending_requests: 1.5}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({pending_requests: '0'}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({coverage: {reporting_students: -1, total_students: 3, eligible_devices: 2}}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({coverage: {reporting_students: 2.5, total_students: 3, eligible_devices: 2}}), 'today')).toBeNull()
  })

  it('rejects malformed category lists', () => {
    expect(normalizeOverviewScreenTime(validResponse({categories: {}}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({categories: [null]}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({categories: [{average_ms: 1, share: 1}]}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({categories: [{id: 'social', average_ms: -1, share: 1}]}), 'today')).toBeNull()
    expect(normalizeOverviewScreenTime(validResponse({categories: [{id: 'social', average_ms: 1, share: '1'}]}), 'today')).toBeNull()
  })

  it('sorts categories by time, keeps catalog order for ties, and drops unknown ids', () => {
    const categories = overviewScreenTimeCategories(normalizeOverviewScreenTime(validResponse({
      categories: [
        {id: 'social', average_ms: 2_000, share: 0.5},
        {id: 'audio', average_ms: 2_000, share: 0.5},
        {id: 'unknown-category', average_ms: 2_000, share: 0.5},
      ],
    }), 'today'))
    expect(categories.map(category => category.id)).toEqual(['audio', 'social'])
    const sorted = overviewScreenTimeCategories(normalizeOverviewScreenTime(validResponse({
      categories: [
        {id: 'audio', average_ms: 1_000, share: 0.1},
        {id: 'video', average_ms: 3_000, share: 0.3},
        {id: 'social', average_ms: 6_000, share: 0.6},
      ],
    }), 'today'))
    expect(sorted.map(category => category.id)).toEqual(['social', 'video', 'audio'])
  })
})

describe('school calendar boundaries', () => {
  it('resolves the day and next midnight in the authoritative timezone', () => {
    const beforeMidnight = Date.parse('2026-09-10T20:59:30Z')
    const atMidnight = Date.parse('2026-09-10T21:00:00Z')
    expect(schoolLocalDay('Europe/Istanbul', beforeMidnight)).toBe('2026-09-10')
    expect(schoolLocalDay('Europe/Istanbul', atMidnight)).toBe('2026-09-11')
    expect(nextSchoolMidnight('Europe/Istanbul', beforeMidnight)).toBe(atMidnight)
  })

  it('resolves the next midnight across a daylight-saving transition', () => {
    // US spring-forward 2026-03-08: midnight before is EST (05:00Z), after is EDT (04:00Z).
    expect(nextSchoolMidnight('America/New_York', Date.parse('2026-03-07T22:00:00Z'))).toBe(Date.parse('2026-03-08T05:00:00Z'))
    expect(nextSchoolMidnight('America/New_York', Date.parse('2026-03-08T16:00:00Z'))).toBe(Date.parse('2026-03-09T04:00:00Z'))
    expect(schoolLocalDay('America/New_York', Date.parse('2026-03-08T04:30:00Z'))).toBe('2026-03-07')
    expect(schoolLocalDay('America/New_York', Date.parse('2026-03-08T05:30:00Z'))).toBe('2026-03-08')
  })

  it('returns null for invalid timezones', () => {
    expect(schoolLocalDay('Not/AZone', 0)).toBeNull()
    expect(nextSchoolMidnight('Not/AZone', 0)).toBeNull()
  })
})