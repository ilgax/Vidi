import {describe, expect, it} from 'vitest'
import {buildActivityGeometry, buildDonutGeometry, smoothActivityLinePath} from './dnsChartMath'

describe('DNS chart geometry', () => {
  it('returns an explicit empty geometry for no activity', () => {
    const geometry = buildActivityGeometry([], {
      width: 760,
      height: 236,
      left: 36,
      right: 18,
      top: 18,
      bottom: 32,
    })

    expect(geometry.points).toEqual([])
    expect(geometry.allowedArea).toBe('')
    expect(geometry.blockedArea).toBe('')
  })

  it('keeps constant activity finite and stacked', () => {
    const geometry = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: 4, allowed: 3, blocked: 1},
      {start: '2026-08-01T01:00:00Z', total: 4, allowed: 3, blocked: 1},
    ], {
      width: 760,
      height: 236,
      left: 36,
      right: 18,
      top: 18,
      bottom: 32,
    })

    expect(geometry.maxValue).toBe(4)
    expect(geometry.points.every((point) => Number.isFinite(point.x) && Number.isFinite(point.totalY))).toBe(true)
    expect(geometry.points[0]?.allowedY).toBeGreaterThan(geometry.points[0]?.totalY ?? 0)
    expect(geometry.allowedArea).toContain(' C ')
    expect(geometry.blockedArea).toContain(' C ')
  })

  it('smooths between exact bucket points without overshooting their endpoint values', () => {
    const geometry = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: 0, allowed: 0, blocked: 0},
      {start: '2026-08-01T01:00:00Z', total: 10, allowed: 4, blocked: 6},
      {start: '2026-08-01T02:00:00Z', total: 0, allowed: 0, blocked: 0},
    ], {width: 200, height: 100, left: 0, right: 0, top: 0, bottom: 0})

    const path = smoothActivityLinePath(geometry.points, (point) => point.totalY)
    expect(path).toMatch(/^M 0 100 C /)
    expect(path).toContain(' 100 0 C ')
    expect(path).toMatch(/ 200 100$/)
    expect(path).not.toContain(' L ')
    expect(path).not.toMatch(/NaN|Infinity/)
  })

  it('builds donut segments whose percentages cover the full circle', () => {
    const geometry = buildDonutGeometry([
      {kind: 'category', category_id: 'adult', count: 2},
      {kind: 'manual', category_id: null, count: 1},
    ], {cx: 100, cy: 100, outerRadius: 68, innerRadius: 42})

    expect(geometry.total).toBe(3)
    expect(geometry.segments).toHaveLength(2)
    expect(geometry.segments.reduce((sum, segment) => sum + segment.percentage, 0)).toBeCloseTo(1)
    expect(geometry.segments[0]?.selection).toEqual({kind: 'category', category_id: 'adult'})
  })
})
