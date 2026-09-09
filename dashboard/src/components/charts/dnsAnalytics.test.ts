import {describe, expect, it} from 'vitest'
import {
  applyLiveDnsLog,
  dnsQueryShare,
  classifyDnsLog,
  eventsAfterCutoff,
  filterDnsLogs,
  mergeRecentDnsLogs,
  rememberDnsLogId,
  visibleDnsActivity,
} from './dnsAnalytics'
import type {DnsLogEntry, DnsStatsSnapshot} from './types'

const knownCategories = new Set(['adult', 'malware'])

describe('domain share of total DNS queries', () => {
  it('uses all queries in the selected range, including domains outside the top list', () => {
    expect(dnsQueryShare(4820, 19424)).toBeCloseTo(.24815, 4)
    expect(dnsQueryShare(4820, 40000)).toBeCloseTo(.1205, 4)
  })

  it('handles empty and invalid totals without showing NaN or exceeding 100 percent', () => {
    expect(dnsQueryShare(3, 0)).toBe(0)
    expect(dnsQueryShare(3, Number.NaN)).toBe(0)
    expect(dnsQueryShare(Number.POSITIVE_INFINITY, 3)).toBe(0)
    expect(dnsQueryShare(-1, 3)).toBe(0)
    expect(dnsQueryShare(5, 3)).toBe(1)
  })
})

function log(overrides: Partial<DnsLogEntry> = {}): DnsLogEntry {
  return {
    id: 11,
    device_id: 'device-1',
    domain: 'example.test',
    queried_at: '2026-08-01T00:30:00Z',
    blocked: false,
    ...overrides,
  }
}

function snapshot(): DnsStatsSnapshot {
  return {
    total: 4,
    blocked: 1,
    top_domains: [{domain: 'example.test', count: 4, blocked_count: 1}],
    chart: {
      window: 'today',
      timezone: 'UTC',
      range_start: '2026-08-01T00:00:00Z',
      range_end: '2026-08-02T00:00:00Z',
      generated_at: '2026-08-01T01:00:00Z',
      granularity: 'hour',
      through_log_id: 10,
      activity: [
        {start: '2026-08-01T00:00:00Z', total: 4, allowed: 3, blocked: 1},
        {start: '2026-08-01T01:00:00Z', total: 0, allowed: 0, blocked: 0},
        {start: '2026-08-01T02:00:00Z', total: 0, allowed: 0, blocked: 0},
        {start: '2026-08-01T23:00:00Z', total: 0, allowed: 0, blocked: 0},
      ],
      breakdown: [{kind: 'category', category_id: 'adult', count: 1}],
    },
  }
}

describe('DNS analytics reconciliation', () => {
  it('uses explicit manual, then primary known category, then other semantics', () => {
    expect(classifyDnsLog({blocked: false}, knownCategories)).toBeNull()
    expect(classifyDnsLog({blocked: true, block_categories: ['adult', 'malware'], block_reason: 'manual'}, knownCategories)).toEqual({kind: 'manual'})
    expect(classifyDnsLog({blocked: true, block_reason: 'manual'}, knownCategories)).toEqual({kind: 'manual'})
    expect(classifyDnsLog({blocked: true, block_categories: ['unknown']}, knownCategories)).toEqual({kind: 'other'})
  })

  it('applies a new event once to all aggregate surfaces and ignores replay', () => {
    const allowed = applyLiveDnsLog(snapshot(), log({id: 11, domain: 'allowed.test'}), knownCategories)
    expect(allowed.total).toBe(5)
    expect(allowed.blocked).toBe(1)
    expect(allowed.chart.activity[0]).toMatchObject({total: 5, allowed: 4, blocked: 1})
    expect(allowed.top_domains[0]).toMatchObject({domain: 'example.test', count: 4})

    const blocked = applyLiveDnsLog(allowed, log({id: 12, blocked: true, block_reason: 'manual', domain: 'blocked.test'}), knownCategories)
    expect(blocked.total).toBe(6)
    expect(blocked.blocked).toBe(2)
    expect(blocked.chart.breakdown).toContainEqual({kind: 'manual', count: 1})
    expect(applyLiveDnsLog(blocked, log({id: 12, blocked: true}), knownCategories)).toBe(blocked)
  })

  it('filters live logs by status and exact breakdown selection', () => {
    const logs = [
      log({id: 1, blocked: false}),
      log({id: 2, blocked: true, block_categories: ['adult']}),
      log({id: 3, blocked: true, block_reason: 'manual'}),
      log({id: 4, blocked: true, block_categories: ['unknown']}),
    ]

    expect(filterDnsLogs(logs, 'allowed', null, knownCategories)).toHaveLength(1)
    expect(filterDnsLogs(logs, 'blocked', {kind: 'category', category_id: 'adult'}, knownCategories).map((item) => item.id)).toEqual([2])
    expect(filterDnsLogs(logs, null, {kind: 'other'}, knownCategories).map((item) => item.id)).toEqual([4])
  })

  it('bounds recent logs, deduplicates IDs, and replays only above the cutoff', () => {
    expect(mergeRecentDnsLogs([log({id: 1}), log({id: 2})], [log({id: 2, domain: 'new.test'}), log({id: 3})], 2).map((item) => item.id)).toEqual([3, 2])
    const seen = new Set<number>()
    const order: number[] = []
    expect(rememberDnsLogId(seen, order, 4, 2)).toBe(true)
    expect(rememberDnsLogId(seen, order, 4, 2)).toBe(false)
    expect(rememberDnsLogId(seen, order, 5, 2)).toBe(true)
    expect(rememberDnsLogId(seen, order, 6, 2)).toBe(true)
    expect([...seen]).toEqual([5, 6])
    expect(eventsAfterCutoff([log({id: 13}), log({id: 11}), log({id: 13, domain: 'latest.test'}), log({id: 10})], 10).map((item) => [item.id, item.domain])).toEqual([[11, 'example.test'], [13, 'latest.test']])
  })

  it('V178 hides future today buckets while retaining the full seven-day series', () => {
    const today = snapshot()
    expect(visibleDnsActivity(today.chart).map((point) => point.start)).toEqual([
      '2026-08-01T00:00:00Z',
      '2026-08-01T01:00:00Z',
    ])

    const sevenDays = {...today.chart, window: '7d' as const}
    expect(visibleDnsActivity(sevenDays)).toHaveLength(today.chart.activity.length)
  })

  it('V178 advances the visible today cutoff when a newer live event is accepted', () => {
    const updated = applyLiveDnsLog(snapshot(), log({
      id: 12,
      queried_at: '2026-08-01T02:30:00Z',
    }), knownCategories)

    expect(updated.chart.generated_at).toBe('2026-08-01T02:30:00Z')
    expect(visibleDnsActivity(updated.chart).at(-1)?.start).toBe('2026-08-01T02:00:00Z')
  })
})
