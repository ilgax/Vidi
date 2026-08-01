import {describe, expect, it} from 'vitest'
import {
  buildDnsBreakdownGeometry,
  deterministicSegmentKey,
  normalizeDnsBreakdown,
} from './dnsBreakdownMath'

describe('DNS breakdown bar math', () => {
  it('returns an explicit empty geometry for empty data', () => {
    expect(buildDnsBreakdownGeometry([])).toEqual({total: 0, items: []})
  })

  it('normalizes invalid, negative, and zero counts out of the data', () => {
    const geometry = normalizeDnsBreakdown([
      {kind: 'category', category_id: 'invalid', count: Number.NaN},
      {kind: 'manual', category_id: null, count: -4},
      {kind: 'other', category_id: null, count: Number.POSITIVE_INFINITY},
      {kind: 'category', category_id: 'zero', count: 0},
      {kind: 'category', category_id: 'safe', count: 2},
    ])

    expect(geometry.total).toBe(2)
    expect(geometry.items).toHaveLength(1)
    expect(geometry.items[0]?.item).toEqual({kind: 'category', category_id: 'safe', count: 2})
  })

  it('ranks by descending count while deriving exact percentages from one total', () => {
    const geometry = buildDnsBreakdownGeometry([
      {kind: 'category', category_id: 'adult', count: 2},
      {kind: 'manual', category_id: null, count: 3},
      {kind: 'other', category_id: null, count: 5},
    ])

    expect(geometry.total).toBe(10)
    expect(geometry.items.map((item) => item.selection)).toEqual([
      {kind: 'other'},
      {kind: 'manual'},
      {kind: 'category', category_id: 'adult'},
    ])
    expect(geometry.items.map((item) => item.percentage)).toEqual([0.5, 0.3, 0.2])
    expect(geometry.items.reduce((sum, item) => sum + item.percentage, 0)).toBeCloseTo(1, 12)
    expect(geometry.items.map((item) => item.width)).toEqual([50, 30, 20])
  })

  it('uses original input order as the deterministic tie-breaker', () => {
    const geometry = buildDnsBreakdownGeometry([
      {kind: 'other', category_id: null, count: 2},
      {kind: 'category', category_id: 'work', count: 3},
      {kind: 'manual', category_id: null, count: 2},
      {kind: 'category', category_id: 'school', count: 3},
      {kind: 'category', category_id: 'home', count: 1},
    ])

    expect(geometry.items.map((item) => item.selection)).toEqual([
      {kind: 'category', category_id: 'work'},
      {kind: 'category', category_id: 'school'},
      {kind: 'other'},
      {kind: 'manual'},
      {kind: 'category', category_id: 'home'},
    ])
  })

  it('preserves the exact selection payload shape and deterministic keys', () => {
    const breakdown = [
      {kind: 'category' as const, category_id: 'adult', count: 2},
      {kind: 'manual' as const, category_id: null, count: 1},
      {kind: 'other' as const, category_id: null, count: 1},
      {kind: 'category' as const, category_id: 'adult', count: 1},
    ]
    const first = buildDnsBreakdownGeometry(breakdown)
    const second = buildDnsBreakdownGeometry(breakdown)

    expect(first.items.map((item) => item.selection)).toEqual([
      {kind: 'category', category_id: 'adult'},
      {kind: 'manual'},
      {kind: 'other'},
      {kind: 'category', category_id: 'adult'},
    ])
    expect(first.items.map((item) => item.key)).toEqual([
      'category:adult',
      'manual',
      'other',
      'category:adult:1',
    ])
    expect(first.items.map((item) => item.key)).toEqual(second.items.map((item) => item.key))
    expect(deterministicSegmentKey({kind: 'category', category_id: 'adult'})).toBe('category:adult')
    expect(deterministicSegmentKey({kind: 'manual'})).toBe('manual')
    expect(deterministicSegmentKey({kind: 'other'})).toBe('other')
  })
})
